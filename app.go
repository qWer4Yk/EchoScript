package main

import (
	"archive/tar"
	"archive/zip"
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"fyne.io/systray"
	"github.com/shirou/gopsutil/v3/cpu"
	"github.com/shirou/gopsutil/v3/disk"
	"github.com/shirou/gopsutil/v3/mem"
	"github.com/ulikunitz/xz"
	wruntime "github.com/wailsapp/wails/v2/pkg/runtime"
)

// ---------- Конфигурация ----------

type Config struct {
	SaveDir     string `json:"saveDir"`
	Language    string `json:"language"`
	Format      string `json:"format"`
	Model       string `json:"model"`
	Threads     int    `json:"threads"`
	Variant     string `json:"variant"`
	OllamaURL   string `json:"ollamaUrl"`
	OllamaModel string `json:"ollamaModel"`
	OllamaAuto  bool   `json:"ollamaAuto"`
	InboxDir    string `json:"inboxDir"`
	InboxWatch  bool   `json:"inboxWatch"`
	BaseName    string `json:"baseName"`
	HookCmd     string `json:"hookCmd"`
}

var cfgMu sync.RWMutex
var cfg Config

func defaultConfig() Config {
	home, _ := os.UserHomeDir()
	return Config{
		SaveDir:     filepath.Join(home, "Documents", "EchoScript"),
		Language:    "ru",
		Format:      "txt",
		Model:       "",
		Threads:     0,
		Variant:     "cpu",
		OllamaURL:   "http://127.0.0.1:11434",
		OllamaModel: "llama3.2",
		OllamaAuto:  false,
		InboxDir:    filepath.Join(home, "Music", "EchoScript-Inbox"),
		InboxWatch:  false,
		BaseName:    "Лекция",
		HookCmd:     "",
	}
}

func configPath() string { return filepath.Join(configDir(), "config.json") }
func configDir() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		home, _ := os.UserHomeDir()
		dir = home
	}
	dir = filepath.Join(dir, "EchoScript")
	_ = os.MkdirAll(dir, 0700)
	return dir
}

func loadConfig() Config {
	cfgMu.Lock()
	defer cfgMu.Unlock()
	cfg = defaultConfig()
	data, err := os.ReadFile(configPath())
	if err == nil {
		_ = json.Unmarshal(data, &cfg)
	}
	return cfg
}

func saveConfig() error {
	cfgMu.RLock()
	data, err := json.MarshalIndent(cfg, "", "  ")
	cfgMu.RUnlock()
	if err != nil {
		return err
	}
	return os.WriteFile(configPath(), data, 0600)
}

func sanitizeBaseName(s string) string {
	s = strings.TrimSpace(s)
	re := regexp.MustCompile(`[\x00-\x1f<>:"/\\|?*]`)
	s = re.ReplaceAllString(s, "")
	if len(s) > 50 {
		s = s[:50]
	}
	if s == "" {
		s = "Запись"
	}
	return s
}

func sanitizeLanguage(s string) string {
	switch s {
	case "ru", "en", "auto", "":
		return s
	default:
		return "auto"
	}
}

// ---------- Системная информация ----------

type SystemInfo struct {
	CPUName string `json:"cpuName"`
	Threads int    `json:"threads"`
	RamGB   int    `json:"ramGb"`
}

func GetSystemInfo() SystemInfo {
	info := SystemInfo{Threads: runtime.NumCPU()}
	if names, err := cpu.Info(); err == nil && len(names) > 0 {
		info.CPUName = names[0].ModelName
	}
	if vm, err := mem.VirtualMemory(); err == nil {
		info.RamGB = int(vm.Total / 1024 / 1024 / 1024)
	}
	return info
}

func RecommendModel() string {
	sys := GetSystemInfo()
	switch {
	case sys.RamGB >= 16:
		return "medium"
	case sys.RamGB >= 8:
		return "small"
	default:
		return "base"
	}
}

func effectiveThreads(cfgThreads int) int {
	if cfgThreads <= 0 {
		ncpu := runtime.NumCPU()
		if ncpu <= 4 {
			return ncpu
		} else if ncpu <= 8 {
			return ncpu - 1
		}
		// Для многоядерных систем (12, 16+ потоков):
		// В whisper.cpp больше 8 потоков часто не дает прироста скорости
		// из-за пропускной способности памяти, но забивает систему на 100%.
		return 8
	}
	if cfgThreads < 1 {
		return 1
	}
	return cfgThreads
}

// ---------- Пути окружения ----------

func dataBinDir() string {
	dir := filepath.Join(configDir(), "bin")
	_ = os.MkdirAll(dir, 0700)
	return dir
}

func modelsDir() string {
	dir := filepath.Join(configDir(), "models")
	_ = os.MkdirAll(dir, 0700)
	return dir
}

func whisperBin() string {
	name := "whisper-cli"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dataBinDir(), name)
}

func ffmpegBin() string {
	name := "ffmpeg"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return filepath.Join(dataBinDir(), name)
}

func getFFmpegPath() (string, error) {
	if _, err := os.Stat(ffmpegBin()); err == nil {
		return ffmpegBin(), nil
	}
	if p, err := exec.LookPath("ffmpeg"); err == nil {
		return p, nil
	}
	return "", fmt.Errorf("ffmpeg не найден — установите его")
}

func getWhisperPath() (string, error) {
	if _, err := os.Stat(whisperBin()); err == nil {
		return whisperBin(), nil
	}
	if p, err := exec.LookPath("whisper-cli"); err == nil {
		return p, nil
	}
	if home, err := os.UserHomeDir(); err == nil {
		localPath := filepath.Join(home, "whisper.cpp", "build", "bin", "whisper-cli")
		if _, err := os.Stat(localPath); err == nil {
			return localPath, nil
		}
	}
	return "", fmt.Errorf("движок whisper-cli не найден — выполните переустановку в настройках")
}

func isModelFile(name string) bool {
	return strings.HasPrefix(name, "ggml-") && strings.HasSuffix(name, ".bin")
}

func ListInstalledModels() []string {
	entries, err := os.ReadDir(modelsDir())
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if !e.IsDir() && isModelFile(e.Name()) && !strings.HasSuffix(e.Name(), ".corrupt") {
			out = append(out, strings.TrimSuffix(strings.TrimPrefix(e.Name(), "ggml-"), ".bin"))
		}
	}
	sort.Strings(out)
	return out
}

type EnvInfo struct {
	WhisperPath string   `json:"whisperPath"`
	FfmpegPath  string   `json:"ffmpegPath"`
	Models      []string `json:"models"`
	OS          string   `json:"os"`
	Arch        string   `json:"arch"`
}

func DetectEnvironment() EnvInfo {
	env := EnvInfo{OS: runtime.GOOS, Arch: runtime.GOARCH}
	if p, err := getWhisperPath(); err == nil {
		env.WhisperPath = p
	}
	if p, err := getFFmpegPath(); err == nil {
		env.FfmpegPath = p
	}
	env.Models = ListInstalledModels()
	return env
}

func (a *App) GetConfig() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg
}

func (a *App) SaveSettings(c Config) (bool, error) {
	cfgMu.Lock()
	c.SaveDir = filepath.Clean(c.SaveDir)
	c.BaseName = sanitizeBaseName(c.BaseName)
	c.Language = sanitizeLanguage(c.Language)
	if c.Threads < 0 || c.Threads > 64 {
		c.Threads = 0
	}
	switch c.Format {
	case "txt", "srt", "vtt":
	default:
		c.Format = "txt"
	}
	switch c.Variant {
	case "cpu", "vulkan":
	default:
		c.Variant = "cpu"
	}
	cfg = c
	cfgMu.Unlock()
	if err := saveConfig(); err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) OpenInFolder(path string) (bool, error) {
	dir := filepath.Dir(path)
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("explorer", dir)
	case "darwin":
		cmd = exec.Command("open", dir)
	default:
		cmd = exec.Command("xdg-open", dir)
	}
	if err := cmd.Start(); err != nil {
		return false, err
	}
	go func() { _ = cmd.Wait() }()
	return true, nil
}

// ---------- Bootstrap и загрузка ----------

type BootstrapEvent struct {
	Stage   string  `json:"stage"`
	Percent float64 `json:"percent"`
	Message string  `json:"message"`
}

func (a *App) emit(event string, data ...interface{}) {
	if a.ctx == nil {
		return
	}
	wruntime.EventsEmit(a.ctx, event, data...)
}

func (a *App) emitBootstrap(stage string, pct float64, msg string) {
	a.emit("bootstrap:progress", BootstrapEvent{Stage: stage, Percent: pct, Message: msg})
}

func (a *App) Bootstrap() {
	env := DetectEnvironment()
	if env.WhisperPath == "" {
		a.emitBootstrap("whisper", 0, "Скачиваю движок распознавания…")
		if err := ensureWhisperCLI(); err != nil {
			a.emitBootstrap("error", 0, "Не удалось установить движок: "+err.Error())
			return
		}
	}
	if env.FfmpegPath == "" {
		a.emitBootstrap("ffmpeg", 0, "Скачиваю аудио-конвертер…")
		if err := ensureFfmpeg(); err != nil {
			a.emitBootstrap("error", 0, "Не удалось установить ffmpeg: "+err.Error())
			return
		}
	}
	models := ListInstalledModels()
	if len(models) == 0 {
		rec := RecommendModel()
		a.emitBootstrap("model", 0, "Скачиваю модель "+rec+"…")
		if _, err := a.DownloadModel(rec); err != nil {
			a.emitBootstrap("error", 0, "Не удалось скачать модель: "+err.Error())
			return
		}
	}
	if err := verifyModels(); err != nil {
		a.emitBootstrap("error", 0, "Проверка моделей: "+err.Error())
		return
	}
	a.emitBootstrap("done", 100, "Готово")
}

func containsAny(s string, subs ...string) bool {
	for _, sub := range subs {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func fallbackWhisperAsset(variant string) (url string, name string) {
	tag := "b5130"
	switch runtime.GOOS {
	case "windows":
		if variant == "vulkan" {
			return fmt.Sprintf("https://github.com/ggml-org/whisper.cpp/releases/download/%s/whisper-blas-bin-x64.zip", tag), "whisper-blas-bin-x64.zip"
		}
		return fmt.Sprintf("https://github.com/ggml-org/whisper.cpp/releases/download/%s/whisper-bin-x64.zip", tag), "whisper-bin-x64.zip"
	case "darwin":
		return fmt.Sprintf("https://github.com/ggml-org/whisper.cpp/releases/download/%s/whisper-%s-xcframework.zip", tag, tag), "whisper-xcframework.zip"
	default: // Linux
		if runtime.GOARCH == "arm64" {
			return fmt.Sprintf("https://github.com/ggml-org/whisper.cpp/releases/download/%s/whisper-bin-ubuntu-arm64.tar.gz", tag), "whisper-bin-ubuntu-arm64.tar.gz"
		}
		return fmt.Sprintf("https://github.com/ggml-org/whisper.cpp/releases/download/%s/whisper-bin-ubuntu-x64.tar.gz", tag), "whisper-bin-ubuntu-x64.tar.gz"
	}
}

func latestWhisperAsset(variant string) (url string, name string, err error) {
	api := "https://api.github.com/repos/ggml-org/whisper.cpp/releases?per_page=10"
	req, _ := http.NewRequest("GET", api, nil)
	req.Header.Set("User-Agent", "EchoScript")
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err == nil && resp.StatusCode == http.StatusOK {
		defer resp.Body.Close()
		var releases []struct {
			Assets []struct {
				Name string `json:"name"`
				URL  string `json:"browser_download_url"`
			} `json:"assets"`
		}
		if json.NewDecoder(resp.Body).Decode(&releases) == nil {
			var want []string
			switch runtime.GOOS {
			case "darwin":
				want = []string{"arm64", "macos", "xcframework"}
			case "windows":
				if variant == "vulkan" {
					want = []string{"cublas", "blas-bin-x64", "bin-x64"}
				} else {
					want = []string{"bin-x64", "bin-win"}
				}
			default: // Linux
				if runtime.GOARCH == "arm64" {
					want = []string{"ubuntu-arm64", "bin-linux-arm64", "bin-arm64"}
				} else {
					want = []string{"ubuntu-x64", "bin-linux-x64", "bin-x64", "linux-amd64"}
				}
			}

			for _, rel := range releases {
				if len(rel.Assets) == 0 {
					continue
				}
				for _, pref := range want {
					for _, as := range rel.Assets {
						if strings.Contains(strings.ToLower(as.Name), strings.ToLower(pref)) &&
							(strings.HasSuffix(as.Name, ".zip") || strings.HasSuffix(as.Name, ".tar.gz")) {
							return as.URL, as.Name, nil
						}
					}
				}
			}
		}
	} else if resp != nil {
		resp.Body.Close()
	}

	// Fallback на проверенную стабильную сборку
	fallbackURL, fallbackName := fallbackWhisperAsset(variant)
	return fallbackURL, fallbackName, nil
}

func extractArchiveTo(archivePath, targetDir string) error {
	_ = os.MkdirAll(targetDir, 0700)
	if strings.HasSuffix(archivePath, ".zip") {
		r, err := zip.OpenReader(archivePath)
		if err != nil {
			return err
		}
		defer r.Close()
		for _, f := range r.File {
			if f.FileInfo().IsDir() {
				continue
			}
			base := filepath.Base(f.Name)
			if base == "" || strings.HasPrefix(base, ".") {
				continue
			}
			rc, err := f.Open()
			if err != nil {
				return err
			}
			outPath := filepath.Join(targetDir, base)
			outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
			if err != nil {
				rc.Close()
				return err
			}
			_, err = io.Copy(outFile, rc)
			outFile.Close()
			rc.Close()
			if err != nil {
				return err
			}
		}
		return nil
	}

	if strings.HasSuffix(archivePath, ".tar.gz") || strings.HasSuffix(archivePath, ".tgz") {
		f, err := os.Open(archivePath)
		if err != nil {
			return err
		}
		defer f.Close()
		gr, err := gzip.NewReader(f)
		if err != nil {
			return err
		}
		defer gr.Close()
		tr := tar.NewReader(gr)
		for {
			hdr, err := tr.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				return err
			}
			base := filepath.Base(hdr.Name)
			if base == "" || strings.HasPrefix(base, ".") {
				continue
			}
			outPath := filepath.Join(targetDir, base)
			if hdr.Typeflag == tar.TypeReg {
				outFile, err := os.OpenFile(outPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
				if err != nil {
					return err
				}
				_, err = io.Copy(outFile, tr)
				outFile.Close()
				if err != nil {
					return err
				}
			} else if hdr.Typeflag == tar.TypeSymlink {
				target := filepath.Base(hdr.Linkname)
				_ = os.Remove(outPath)
				_ = os.Symlink(target, outPath)
			}
		}
		return nil
	}

	return fmt.Errorf("неизвестный формат архива: %s", archivePath)
}

var httpClient = &http.Client{
	Timeout: 10 * time.Minute,
	Transport: &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   30 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		TLSHandshakeTimeout:   30 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	},
}

func copyFileOrSymlink(srcPath, dstPath string) error {
	fi, err := os.Lstat(srcPath)
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		target, err := os.Readlink(srcPath)
		if err != nil {
			return err
		}
		_ = os.Remove(dstPath)
		return os.Symlink(target, dstPath)
	}
	in, err := os.Open(srcPath)
	if err != nil {
		return err
	}
	defer in.Close()
	_ = os.Remove(dstPath)
	out, err := os.OpenFile(dstPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, fi.Mode().Perm())
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

func copyLocalWhisperBuild(srcDir, dstDir string) error {
	entries, err := os.ReadDir(srcDir)
	if err != nil {
		return err
	}
	_ = os.MkdirAll(dstDir, 0700)
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if strings.HasPrefix(name, "whisper-cli") || strings.Contains(name, ".so") || strings.HasSuffix(name, ".dll") {
			s := filepath.Join(srcDir, name)
			d := filepath.Join(dstDir, name)
			_ = copyFileOrSymlink(s, d)
		}
	}
	return nil
}

func downloadFile(dst, src string) error {
	urls := []string{src}
	if strings.HasPrefix(src, "https://github.com/") {
		urls = append(urls, "https://ghfast.top/"+src)
	}

	var lastErr error
	for _, u := range urls {
		for attempt := 1; attempt <= 2; attempt++ {
			req, err := http.NewRequest("GET", u, nil)
			if err != nil {
				lastErr = err
				continue
			}
			req.Header.Set("User-Agent", "EchoScript/1.0")

			resp, err := httpClient.Do(req)
			if err != nil {
				lastErr = err
				time.Sleep(time.Duration(attempt) * time.Second)
				continue
			}
			if resp.StatusCode != http.StatusOK {
				resp.Body.Close()
				lastErr = fmt.Errorf("bad HTTP status: %s", resp.Status)
				time.Sleep(time.Duration(attempt) * time.Second)
				continue
			}
			out, err := os.Create(dst)
			if err != nil {
				resp.Body.Close()
				return err
			}
			_, err = io.Copy(out, resp.Body)
			out.Close()
			resp.Body.Close()
			if err != nil {
				lastErr = err
				_ = os.Remove(dst)
				time.Sleep(time.Duration(attempt) * time.Second)
				continue
			}
			return nil
		}
	}
	return fmt.Errorf("не удалось скачать после попыток: %v", lastErr)
}

func unzipFind(zipPath, want string) ([]byte, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, err
	}
	defer r.Close()
	for _, f := range r.File {
		if filepath.Base(f.Name) == want || strings.HasSuffix(f.Name, want) {
			rc, err := f.Open()
			if err != nil {
				return nil, err
			}
			defer rc.Close()
			return io.ReadAll(rc)
		}
	}
	return nil, fmt.Errorf("файл %s не найден в архиве", want)
}

func extractTarXzFind(xzPath, want string) ([]byte, error) {
	f, err := os.Open(xzPath)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	xzReader, err := xz.NewReader(f)
	if err != nil {
		return nil, err
	}
	tr := tar.NewReader(xzReader)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		if filepath.Base(hdr.Name) == want || strings.HasSuffix(hdr.Name, want) {
			return io.ReadAll(tr)
		}
	}
	return nil, fmt.Errorf("файл %s не найден в архиве", want)
}

func ensureWhisperCLI() error {
	// 1. Проверяем локальную сборку в домашней папке пользователя
	if home, err := os.UserHomeDir(); err == nil {
		localBuildDir := filepath.Join(home, "whisper.cpp", "build", "bin")
		if _, err := os.Stat(filepath.Join(localBuildDir, "whisper-cli")); err == nil {
			if err := copyLocalWhisperBuild(localBuildDir, dataBinDir()); err == nil {
				bin := whisperBin()
				if _, err := os.Stat(bin); err == nil {
					_ = os.Chmod(bin, 0755)
					return nil
				}
			}
		}
	}

	// 2. Скачивание с GitHub / зеркала
	cfgMu.RLock()
	variant := cfg.Variant
	cfgMu.RUnlock()
	u, name, err := latestWhisperAsset(variant)
	if err != nil {
		return err
	}
	tmp := filepath.Join(os.TempDir(), name)
	if err := downloadFile(tmp, u); err != nil {
		return fmt.Errorf("ошибка скачивания движка whisper: %v", err)
	}
	defer os.Remove(tmp)

	if err := extractArchiveTo(tmp, dataBinDir()); err != nil {
		return fmt.Errorf("ошибка распаковки архива движка: %v", err)
	}

	bin := whisperBin()
	if _, err := os.Stat(bin); err != nil {
		return fmt.Errorf("whisper-cli не найден в папке %s после распаковки", dataBinDir())
	}
	_ = os.Chmod(bin, 0755)
	return nil
}

func ensureFfmpeg() error {
	var u, name string
	switch runtime.GOOS {
	case "windows":
		u = "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-win64-gpl.zip"
		name = "ffmpeg.exe"
	case "darwin":
		return fmt.Errorf("на macOS установите ffmpeg через Homebrew")
	default:
		u = "https://github.com/BtbN/FFmpeg-Builds/releases/download/latest/ffmpeg-master-latest-linux64-gpl.tar.xz"
		name = "ffmpeg"
	}
	tmp := filepath.Join(os.TempDir(), "ffmpeg-dl")
	if err := downloadFile(tmp, u); err != nil {
		return err
	}
	defer os.Remove(tmp)
	var data []byte
	var err error
	if runtime.GOOS == "windows" {
		data, err = unzipFind(tmp, name)
	} else {
		data, err = extractTarXzFind(tmp, "bin/"+name)
		if err != nil {
			data, err = extractTarXzFind(tmp, name)
		}
	}
	if err != nil {
		return err
	}
	return os.WriteFile(ffmpegBin(), data, 0700)
}

// ---------- Проверка целостности моделей ----------

var hfMu sync.Mutex
var hfHashes map[string]string
var hfLoaded bool

func (a *App) fetchHFHashes() map[string]string {
	hfMu.Lock()
	defer hfMu.Unlock()
	if hfLoaded {
		return hfHashes
	}
	hfHashes = map[string]string{}
	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Get("https://huggingface.co/api/models/ggerganov/whisper.cpp/tree/main")
	if err == nil {
		defer resp.Body.Close()
		var files []struct {
			Path string `json:"path"`
			Lfs  struct {
				Sha256 string `json:"sha256"`
			} `json:"lfs"`
		}
		if json.NewDecoder(resp.Body).Decode(&files) == nil {
			for _, f := range files {
				if isModelFile(f.Path) && f.Lfs.Sha256 != "" {
					hfHashes[f.Path] = f.Lfs.Sha256
				}
			}
		}
	}
	hfLoaded = true
	return hfHashes
}

func manifestPath() string { return filepath.Join(modelsDir(), "models-manifest.json") }

func loadManifest() map[string]string {
	m := map[string]string{}
	data, err := os.ReadFile(manifestPath())
	if err == nil {
		_ = json.Unmarshal(data, &m)
	}
	return m
}

func saveManifest(m map[string]string) error {
	data, _ := json.MarshalIndent(m, "", "  ")
	return os.WriteFile(manifestPath(), data, 0600)
}

func hashFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func verifyModels() error {
	hf := aApp.fetchHFHashes()
	manifest := loadManifest()
	entries, err := os.ReadDir(modelsDir())
	if err != nil {
		return err
	}
	for _, e := range entries {
		if e.IsDir() || !isModelFile(e.Name()) {
			continue
		}
		path := filepath.Join(modelsDir(), e.Name())
		sum, err := hashFile(path)
		if err != nil {
			continue
		}
		known := false
		if want, ok := hf[e.Name()]; ok {
			known = true
			if want != sum {
				_ = os.Rename(path, path+".corrupt")
				continue
			}
		}
		if want, ok := manifest[e.Name()]; ok {
			known = true
			if want != sum {
				_ = os.Rename(path, path+".corrupt")
				continue
			}
		}
		if !known {
			manifest[e.Name()] = sum
		}
	}
	return saveManifest(manifest)
}

type ModelInfo struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Size int64  `json:"size"`
}

func (a *App) ListModelsInfo() []ModelInfo {
	var out []ModelInfo
	entries, _ := os.ReadDir(modelsDir())
	for _, e := range entries {
		if e.IsDir() || !isModelFile(e.Name()) {
			continue
		}
		info, _ := e.Info()
		out = append(out, ModelInfo{
			Name: strings.TrimSuffix(strings.TrimPrefix(e.Name(), "ggml-"), ".bin"),
			Path: filepath.Join(modelsDir(), e.Name()),
			Size: info.Size(),
		})
	}
	return out
}

func (a *App) DeleteModel(name string) (bool, error) {
	name = filepath.Base(name)
	if !regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(name) {
		return false, fmt.Errorf("некорректное имя модели")
	}
	path := filepath.Join(modelsDir(), "ggml-"+name+".bin")
	if _, err := os.Stat(path); err != nil {
		return false, err
	}
	if err := os.Remove(path); err != nil {
		return false, err
	}
	return true, nil
}

func (a *App) VerifyModelsNow() (string, error) {
	if err := verifyModels(); err != nil {
		return "", err
	}
	return "Проверка завершена", nil
}

func (a *App) DownloadModel(name string) (bool, error) {
	name = filepath.Base(name)
	if !regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(name) {
		return false, fmt.Errorf("некорректное имя модели")
	}
	fname := "ggml-" + name + ".bin"
	dst := filepath.Join(modelsDir(), fname)

	// Защита: если модель уже скачана и установлена, не качаем заново
	if fi, err := os.Stat(dst); err == nil && fi.Size() > 0 {
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "model:progress", map[string]float64{"percent": 100})
		}
		return true, nil
	}

	u := "https://huggingface.co/ggerganov/whisper.cpp/resolve/main/" + fname
	tmp := dst + ".part"
	client := &http.Client{}
	req, _ := http.NewRequest("GET", u, nil)
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return false, fmt.Errorf("сервер вернул %s", resp.Status)
	}
	total := resp.ContentLength
	if total > 0 {
		if usage, err := disk.Usage(modelsDir()); err == nil {
			needed := uint64(float64(total) * 1.2)
			if usage.Free < needed {
				return false, fmt.Errorf("недостаточно места на диске: доступно %d МБ, требуется %d МБ",
					usage.Free/1024/1024, needed/1024/1024)
			}
		}
	}
	f, err := os.Create(tmp)
	if err != nil {
		return false, err
	}
	buf := make([]byte, 1<<20)
	var done int64
	lastEmit := time.Now()
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := f.Write(buf[:n]); werr != nil {
				f.Close()
				os.Remove(tmp)
				return false, werr
			}
			done += int64(n)
			if total > 0 && time.Since(lastEmit) > 500*time.Millisecond {
				pct := float64(done) / float64(total) * 100
				a.emit("model:progress", map[string]float64{"percent": pct})
				lastEmit = time.Now()
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			f.Close()
			os.Remove(tmp)
			return false, rerr
		}
	}
	f.Close()
	sum, err := hashFile(tmp)
	if err == nil {
		hf := aApp.fetchHFHashes()
		if want, ok := hf[fname]; ok && want != sum {
			os.Remove(tmp)
			return false, fmt.Errorf("модель повреждена: хеш не совпадает")
		}
		manifest := loadManifest()
		manifest[fname] = sum
		_ = saveManifest(manifest)
	}
	if err := os.Rename(tmp, dst); err != nil {
		os.Remove(tmp)
		return false, err
	}
	a.emit("model:progress", map[string]float64{"percent": 100})
	return true, nil
}

func (a *App) ReinstallWhisper() (bool, error) {
	if err := ensureWhisperCLI(); err != nil {
		return false, err
	}
	return true, nil
}

// ---------- Транскрибация ----------

type Segment struct {
	StartMs int    `json:"startMs"`
	EndMs   int    `json:"endMs"`
	Text    string `json:"text"`
	Speaker string `json:"speaker"`
}

type TranscribeResult struct {
	Text    string    `json:"text"`
	SegFile string    `json:"segFile"`
	OutFile string    `json:"outFile"`
	Base    string    `json:"base"`
	Segs    []Segment `json:"segs"`
}

var txMutex sync.Mutex

func parseStamp(s string) int {
	var h, m, sec, ms int
	fmt.Sscanf(s, "%d:%d:%d.%d", &h, &m, &sec, &ms)
	return ((h*60+m)*60+sec)*1000 + ms
}

func segmentLine(t string) (int, string, bool) {
	re := regexp.MustCompile(`^\s*\[(\d{2}:\d{2}:\d{2}\.\d{3})\s*-->\s*\d{2}:\d{2}:\d{2}\.\d{3}\]\s*(.*)$`)
	m := re.FindStringSubmatch(t)
	if m == nil {
		return 0, "", false
	}
	return parseStamp(m[1]), strings.TrimSpace(m[2]), true
}

func segmentsToSRT(segs []Segment) string {
	var b strings.Builder
	for i, s := range segs {
		fmt.Fprintf(&b, "%d\n%s --> %s\n%s\n\n", i+1, formatMs(s.StartMs, ","), formatMs(s.EndMs, ","), s.Text)
	}
	return b.String()
}

func segmentsToVTT(segs []Segment) string {
	var b strings.Builder
	b.WriteString("WEBVTT\n\n")
	for _, s := range segs {
		fmt.Fprintf(&b, "%s --> %s\n%s\n\n", formatMs(s.StartMs, "."), formatMs(s.EndMs, "."), s.Text)
	}
	return b.String()
}

func formatMs(ms int, delim string) string {
	h := ms / 3600000
	ms %= 3600000
	m := ms / 60000
	ms %= 60000
	s := ms / 1000
	ms %= 1000
	return fmt.Sprintf("%02d:%02d:%02d%s%03d", h, m, s, delim, ms)
}

func (a *App) SaveSegments(base string, segs []Segment) (string, error) {
	base = sanitizeBaseName(base)
	data, err := json.MarshalIndent(segs, "", "  ")
	if err != nil {
		return "", err
	}
	cfgMu.RLock()
	dir := cfg.SaveDir
	cfgMu.RUnlock()
	_ = os.MkdirAll(dir, 0700)
	path := filepath.Join(dir, base+".segments.json")
	if err := os.WriteFile(path, data, 0600); err != nil {
		return "", err
	}
	return path, nil
}

func nextBaseName(dir, prefix string) string {
	prefix = sanitizeBaseName(prefix)
	n := 1
	for {
		name := fmt.Sprintf("%s %d", prefix, n)
		found := false
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), name+".") {
				found = true
				break
			}
		}
		if !found {
			return name
		}
		n++
	}
}

type TranscribeRequest struct {
	Path      string `json:"path"`
	Model     string `json:"model"`
	Language  string `json:"language"`
	Format    string `json:"format"`
	Translate bool   `json:"translate"`
	BaseName  string `json:"baseName"`
}

func (a *App) StartTranscription(req TranscribeRequest) (TranscribeResult, error) {
	var res TranscribeResult
	if !txMutex.TryLock() {
		return res, fmt.Errorf("уже идёт другая транскрибация")
	}
	defer txMutex.Unlock()

	req.Path = filepath.Clean(req.Path)
	if _, err := os.Stat(req.Path); err != nil {
		return res, fmt.Errorf("файл не найден")
	}

	cfgMu.RLock()
	saveDir := cfg.SaveDir
	threads := effectiveThreads(cfg.Threads)
	variant := cfg.Variant
	ollamaAuto := cfg.OllamaAuto
	cfgMu.RUnlock()
	_ = os.MkdirAll(saveDir, 0700)

	base := nextBaseName(saveDir, sanitizeBaseName(req.BaseName))

	wavPath := filepath.Join(os.TempDir(), base+".wav")
	ffmpegPath, err := getFFmpegPath()
	if err != nil {
		return res, err
	}

	parentCtx := a.ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}

	ffCtx, ffCancel := context.WithTimeout(parentCtx, 10*time.Minute)
	ffcmd := exec.CommandContext(ffCtx, ffmpegPath,
		"-y", "-i", req.Path,
		"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", wavPath)
	var ffErr bytes.Buffer
	ffcmd.Stderr = &ffErr
	unregFF := a.registerCmd(ffcmd)
	ffRunErr := ffcmd.Run()
	unregFF()
	if ffRunErr != nil {
		ffCancel()
		return res, fmt.Errorf("ffmpeg не смог обработать файл: %s", strings.TrimSpace(ffErr.String()))
	}
	ffCancel()
	defer os.Remove(wavPath)

	model := req.Model
	if model == "" {
		model = RecommendModel()
	}
	modelFile := filepath.Join(modelsDir(), "ggml-"+filepath.Base(model)+".bin")
	if _, err := os.Stat(modelFile); err != nil {
		return res, fmt.Errorf("модель %s не установлена", model)
	}

	bin, err := getWhisperPath()
	if err != nil {
		return res, err
	}

	args := []string{
		"-m", modelFile,
		"-f", wavPath,
		"-otxt", "-osrt", "-ovtt", "-oj",
		"-of", filepath.Join(saveDir, base),
		"-t", strconv.Itoa(threads),
		"--print-progress",
	}
	if variant == "cpu" {
		args = append(args, "-ng")
	}
	if req.Language != "" && req.Language != "auto" {
		args = append(args, "-l", req.Language)
	}
	if req.Translate {
		args = append(args, "-tr")
	}

	// Защита от усыпления системы во время длинной транскрибации (система не заснёт)
	exe := bin
	finalArgs := args
	if p, err := exec.LookPath("systemd-inhibit"); err == nil {
		exe = p
		finalArgs = append([]string{
			"--what=idle", "--who=EchoScript", "--why=transcription in progress",
			bin,
		}, args...)
	}

	wCtx, wCancel := context.WithTimeout(parentCtx, 4*time.Hour)
	defer wCancel()
	cmd := exec.CommandContext(wCtx, exe, finalArgs...)
	stdoutPipe, err := cmd.StdoutPipe()
	if err != nil {
		return res, err
	}
	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return res, err
	}
	if err := cmd.Start(); err != nil {
		return res, fmt.Errorf("не удалось запустить движок: %v", err)
	}
	unregCmd := a.registerCmd(cmd)
	defer unregCmd()

	var totalSecs float64
	if fi, err := os.Stat(wavPath); err == nil && fi.Size() > 44 {
		totalSecs = float64(fi.Size()-44) / 32000.0
	}

	segmentRe := regexp.MustCompile(`\[(\d{2}):(\d{2}):(\d{2})[.,](\d{3})\s*-->\s*(\d{2}):(\d{2}):(\d{2})[.,](\d{3})\]\s*(.*)`)
	tsFallbackRe := regexp.MustCompile(`-->\s*(\d{2}):(\d{2}):(\d{2})`)
	progressRe := regexp.MustCompile(`progress\s*=\s*(\d+)%`)
	genericPctRe := regexp.MustCompile(`(\d+)%`)

	formatTime := func(secs float64) string {
		if secs < 0 {
			secs = 0
		}
		s := int(secs)
		h := s / 3600
		m := (s % 3600) / 60
		sec := s % 60
		if h > 0 {
			return fmt.Sprintf("%02d:%02d:%02d", h, m, sec)
		}
		return fmt.Sprintf("%02d:%02d", m, sec)
	}

	var progMu sync.Mutex
	lastPct := -1
	lastCurSec := -1.0

	emitProgress := func(pct int, curSec float64, text string) {
		progMu.Lock()
		defer progMu.Unlock()

		if pct < 0 {
			pct = 0
		}
		if pct > 99 {
			pct = 99
		}
		if curSec > totalSecs && totalSecs > 0 {
			curSec = totalSecs
		}
		if curSec < 0 {
			if totalSecs > 0 {
				curSec = float64(pct) * totalSecs / 100.0
			} else {
				curSec = 0
			}
		}
		if curSec > lastCurSec {
			lastCurSec = curSec
		} else if curSec < lastCurSec {
			curSec = lastCurSec
		}

		if pct < lastPct {
			pct = lastPct
		} else {
			lastPct = pct
		}

		curTimeStr := formatTime(curSec)
		totalTimeStr := formatTime(totalSecs)

		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "transcribe:progress", map[string]interface{}{
				"percent":     pct,
				"currentTime": curTimeStr,
				"totalTime":   totalTimeStr,
				"currentSec":  curSec,
				"totalSec":    totalSecs,
				"text":        text,
			})
		}
	}

	// Стартовое событие 0%
	emitProgress(0, 0, "")

	var stderrBuf bytes.Buffer
	var wg sync.WaitGroup
	wg.Add(2)

	// Читаем stderr (логи, ошибки, whisper_print_progress)
	go func() {
		defer wg.Done()
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		for scanner.Scan() {
			line := scanner.Text()
			stderrBuf.WriteString(line + "\n")
			if m := progressRe.FindStringSubmatch(line); m != nil {
				if p, err := strconv.Atoi(m[1]); err == nil {
					emitProgress(p, -1, "")
				}
			} else if m := genericPctRe.FindStringSubmatch(line); m != nil {
				if p, err := strconv.Atoi(m[1]); err == nil && p <= 100 {
					emitProgress(p, -1, "")
				}
			}
		}
	}()

	// Читаем stdout (построчные сегменты whisper: таймкоды + распознанный текст)
	go func() {
		defer wg.Done()
		scanner := bufio.NewScanner(stdoutPipe)
		scanner.Buffer(make([]byte, 1<<20), 1<<20)
		for scanner.Scan() {
			line := scanner.Text()
			if m := segmentRe.FindStringSubmatch(line); m != nil {
				endH, _ := strconv.Atoi(m[5])
				endM, _ := strconv.Atoi(m[6])
				endS, _ := strconv.Atoi(m[7])
				endMs, _ := strconv.Atoi(m[8])
				curSec := float64(endH*3600+endM*60+endS) + float64(endMs)/1000.0
				segText := strings.TrimSpace(m[9])
				var pct int
				if totalSecs > 0 {
					pct = int((curSec / totalSecs) * 100.0)
				}
				emitProgress(pct, curSec, segText)
			} else if ts := tsFallbackRe.FindStringSubmatch(line); ts != nil {
				h, _ := strconv.Atoi(ts[1])
				m, _ := strconv.Atoi(ts[2])
				s, _ := strconv.Atoi(ts[3])
				curSec := float64(h*3600 + m*60 + s)
				var pct int
				if totalSecs > 0 {
					pct = int((curSec / totalSecs) * 100.0)
				}
				emitProgress(pct, curSec, "")
			}
		}
	}()

	wg.Wait()

	if a.ctx != nil {
		wruntime.EventsEmit(a.ctx, "transcribe:progress", map[string]interface{}{
			"percent":     100,
			"currentTime": formatTime(totalSecs),
			"totalTime":   formatTime(totalSecs),
			"currentSec":  totalSecs,
			"totalSec":    totalSecs,
			"text":        "",
		})
	}

	if err := cmd.Wait(); err != nil {
		return res, fmt.Errorf("транскрибация завершилась с ошибкой: %s", strings.TrimSpace(stderrBuf.String()))
	}

	txtPath := filepath.Join(saveDir, base+".txt")
	textData, err := os.ReadFile(txtPath)
	if err != nil {
		return res, fmt.Errorf("файл результата не найден")
	}

	var segs []Segment
	jsonPath := filepath.Join(saveDir, base+".json")
	if jdata, err := os.ReadFile(jsonPath); err == nil {
		var parsed struct {
			Transcription []struct {
				Timestamps struct {
					From string `json:"from"`
					To   string `json:"to"`
				} `json:"timestamps"`
				Text string `json:"text"`
			} `json:"transcription"`
		}
		if json.Unmarshal(jdata, &parsed) == nil {
			for _, t := range parsed.Transcription {
				segs = append(segs, Segment{
					StartMs: parseStamp(t.Timestamps.From),
					EndMs:   parseStamp(t.Timestamps.To),
					Text:    strings.TrimSpace(t.Text),
				})
			}
		}
	}
	if _, err := a.SaveSegments(base, segs); err == nil {
		res.SegFile = filepath.Join(saveDir, base+".segments.json")
	}

	outFile := txtPath
	switch req.Format {
	case "srt":
		outFile = filepath.Join(saveDir, base+".srt")
	case "vtt":
		outFile = filepath.Join(saveDir, base+".vtt")
	}
	res.Text = string(textData)
	res.OutFile = outFile
	res.Base = base
	res.Segs = segs

	addHistory(res.Base, req.Path, len(res.Text))
	a.MarkConvertedAudioTranscribed(req.Path)

	if ollamaAuto {
		go func(txt string) {
			if r, err := a.SummarizeText(txt); err == nil && r.Summary != "" {
				a.emit("summary:ready", r)
			}
		}(res.Text)
	}

	runHook(res.Base, res.OutFile)

	a.emit("transcribe:done", res)
	return res, nil
}

// ---------- Управление активными процессами и хуками ----------

var activeMu sync.Mutex
var activeCmds []*exec.Cmd

func (a *App) registerCmd(cmd *exec.Cmd) func() {
	activeMu.Lock()
	activeCmds = append(activeCmds, cmd)
	activeMu.Unlock()
	return func() {
		activeMu.Lock()
		defer activeMu.Unlock()
		for i, c := range activeCmds {
			if c == cmd {
				activeCmds = append(activeCmds[:i], activeCmds[i+1:]...)
				break
			}
		}
	}
}

var hookMu sync.Mutex
var hookCmds []*exec.Cmd

func runHook(base, outFile string) {
	cfgMu.RLock()
	hook := cfg.HookCmd
	cfgMu.RUnlock()
	hook = strings.TrimSpace(hook)
	if hook == "" {
		return
	}
	// Передаём пути через переменные окружения, а при подстановке экранируем пробелы/кавычки
	safeBase := strings.ReplaceAll(base, "'", "'\\''")
	safeFile := strings.ReplaceAll(outFile, "'", "'\\''")
	if runtime.GOOS == "windows" {
		hook = strings.ReplaceAll(hook, "{base}", base)
		hook = strings.ReplaceAll(hook, "{file}", outFile)
	} else {
		hook = strings.ReplaceAll(hook, "{base}", safeBase)
		hook = strings.ReplaceAll(hook, "{file}", safeFile)
	}
	var cmd *exec.Cmd
	if runtime.GOOS == "windows" {
		cmd = exec.Command("cmd", "/C", hook)
	} else {
		cmd = exec.Command("sh", "-c", hook)
	}
	cmd.Env = append(os.Environ(),
		"ECHOSCRIPT_BASE="+base,
		"ECHOSCRIPT_FILE="+outFile,
	)
	if err := cmd.Start(); err != nil {
		return
	}
	hookMu.Lock()
	hookCmds = append(hookCmds, cmd)
	hookMu.Unlock()
	go func() {
		_ = cmd.Wait()
		hookMu.Lock()
		for i, c := range hookCmds {
			if c == cmd {
				hookCmds = append(hookCmds[:i], hookCmds[i+1:]...)
				break
			}
		}
		hookMu.Unlock()
	}()
}

// ---------- История ----------

type HistoryEntry struct {
	Base string `json:"base"`
	Date string `json:"date"`
	Size int    `json:"size"`
	Path string `json:"path"`
}

var histMu sync.RWMutex

func historyPath() string { return filepath.Join(configDir(), "history.json") }

type HistoryFile struct {
	Entries []HistoryEntry `json:"entries"`
}

func addHistory(base, source string, size int) {
	histMu.Lock()
	defer histMu.Unlock()
	var hf HistoryFile
	data, err := os.ReadFile(historyPath())
	if err == nil {
		_ = json.Unmarshal(data, &hf)
	}
	entry := HistoryEntry{
		Base: base,
		Date: time.Now().Format("2006-01-02 15:04"),
		Size: size,
		Path: source,
	}
	hf.Entries = append([]HistoryEntry{entry}, hf.Entries...)
	if len(hf.Entries) > 200 {
		hf.Entries = hf.Entries[:200]
	}
	data, _ = json.Marshal(hf)
	_ = os.WriteFile(historyPath(), data, 0600)
}

func (a *App) GetHistory() []HistoryEntry {
	histMu.RLock()
	defer histMu.RUnlock()
	var hf HistoryFile
	data, err := os.ReadFile(historyPath())
	if err == nil {
		_ = json.Unmarshal(data, &hf)
	}
	return hf.Entries
}

func (a *App) SearchHistory(query string) []HistoryEntry {
	all := a.GetHistory()
	if strings.TrimSpace(query) == "" {
		return all
	}
	q := strings.ToLower(query)
	var out []HistoryEntry
	cfgMu.RLock()
	saveDir := cfg.SaveDir
	cfgMu.RUnlock()
	for _, e := range all {
		if strings.Contains(strings.ToLower(e.Base), q) {
			out = append(out, e)
			continue
		}
		txtPath := filepath.Join(saveDir, e.Base+".txt")
		if data, err := os.ReadFile(txtPath); err == nil {
			if strings.Contains(strings.ToLower(string(data)), q) {
				out = append(out, e)
				continue
			}
		}
		if data, err := os.ReadFile(filepath.Join(filepath.Dir(e.Path), e.Base+".txt")); err == nil {
			if strings.Contains(strings.ToLower(string(data)), q) {
				out = append(out, e)
			}
		}
	}
	return out
}

func (a *App) LoadSegments(base string) []Segment {
	base = sanitizeBaseName(base)
	cfgMu.RLock()
	dir := cfg.SaveDir
	cfgMu.RUnlock()
	path := filepath.Join(dir, base+".segments.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var segs []Segment
	_ = json.Unmarshal(data, &segs)
	return segs
}

// ---------- Локальный аудиосервер ----------

type audioServer struct {
	mu    sync.RWMutex
	base  string
	token string
}

var audioSrv audioServer

func (a *App) startAudioServer(ctx context.Context) error {
	tokenBytes := make([]byte, 16)
	if _, err := rand.Read(tokenBytes); err != nil {
		return err
	}
	token := hex.EncodeToString(tokenBytes)

	audioSrv.mu.Lock()
	audioSrv.token = token
	audioSrv.base = ""
	audioSrv.mu.Unlock()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		audioSrv.mu.RLock()
		expectedToken := audioSrv.token
		basePath := audioSrv.base
		audioSrv.mu.RUnlock()

		if r.URL.Query().Get("token") != expectedToken {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if basePath == "" {
			http.Error(w, "no audio", http.StatusNotFound)
			return
		}
		http.ServeFile(w, r, basePath)
	})
	srv := &http.Server{Handler: mux, ReadTimeout: 5 * time.Second}
	go srv.Serve(ln)
	go func() {
		<-ctx.Done()
		shCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}()
	a.audioBase = "http://" + ln.Addr().String()
	return nil
}

func (a *App) GetAudioURL(path string) (string, error) {
	if a.audioBase == "" {
		return "", fmt.Errorf("локальный аудиосервер не запущен")
	}
	path = filepath.Clean(path)
	if _, err := os.Stat(path); err != nil {
		return "", fmt.Errorf("файл не найден")
	}
	audioSrv.mu.Lock()
	audioSrv.base = path
	token := audioSrv.token
	audioSrv.mu.Unlock()
	return a.audioBase + "/audio?token=" + token, nil
}

// ---------- Запись с микрофона ----------

type recorder struct {
	cmd   *exec.Cmd
	stdin io.WriteCloser
	path  string
}

var rec *recorder
var recMu sync.Mutex

func detectDshowAudioDevice() string {
	ff, err := getFFmpegPath()
	if err != nil {
		return "Микрофон"
	}
	cmd := exec.Command(ff, "-list_devices", "true", "-f", "dshow", "-i", "dummy")
	out, _ := cmd.CombinedOutput()
	lines := strings.Split(string(out), "\n")
	for _, l := range lines {
		if strings.Contains(l, "\"") && strings.Contains(l, "audio") {
			re := regexp.MustCompile(`"([^"]+)"`)
			m := re.FindStringSubmatch(l)
			if m != nil {
				return m[1]
			}
		}
	}
	return "Микрофон"
}

func (a *App) ffmpegInputArgs() []string {
	switch runtime.GOOS {
	case "windows":
		return []string{"-f", "dshow", "-i", "audio=" + detectDshowAudioDevice()}
	case "darwin":
		return []string{"-f", "avfoundation", "-i", ":0"}
	default:
		return []string{"-f", "pulse", "-i", "default"}
	}
}

func (a *App) StartRecording() (string, error) {
	recMu.Lock()
	defer recMu.Unlock()
	if rec != nil {
		return "", fmt.Errorf("запись уже идёт")
	}
	ffPath, err := getFFmpegPath()
	if err != nil {
		return "", err
	}
	cfgMu.RLock()
	base := sanitizeBaseName(cfg.BaseName)
	saveDir := cfg.SaveDir
	cfgMu.RUnlock()
	_ = os.MkdirAll(saveDir, 0700)
	name := nextBaseName(saveDir, base)
	path := filepath.Join(saveDir, name+"-raw.wav")
	args := append(a.ffmpegInputArgs(),
		"-ar", "16000", "-ac", "1", "-c:a", "pcm_s16le", path)
	cmd := exec.Command(ffPath, args...)
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return "", fmt.Errorf("не удалось инициализировать stdin: %v", err)
	}
	if err := cmd.Start(); err != nil {
		return "", fmt.Errorf("не удалось начать запись: %v — %s", err, errBuf.String())
	}
	rec = &recorder{cmd: cmd, stdin: stdin, path: path}
	return name, nil
}

func (a *App) StopRecording() (string, error) {
	recMu.Lock()
	defer recMu.Unlock()
	if rec == nil {
		return "", fmt.Errorf("запись не идёт")
	}
	r := rec
	rec = nil

	// Отправляем команду 'q' в stdin для корректной остановки FFmpeg на всех платформах
	if r.stdin != nil {
		_, _ = r.stdin.Write([]byte("q\n"))
		_ = r.stdin.Close()
	} else if r.cmd.Process != nil {
		_ = r.cmd.Process.Signal(os.Interrupt)
	}

	done := make(chan error, 1)
	go func() { done <- r.cmd.Wait() }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		if r.cmd.Process != nil {
			_ = r.cmd.Process.Kill()
		}
		<-done
	}
	if _, err := os.Stat(r.path); err != nil {
		return "", fmt.Errorf("файл записи не создан")
	}
	return r.path, nil
}

// ---------- Саммари (Локальное и Ollama) ----------

type OllamaResult struct {
	Summary  string   `json:"summary"`
	Keywords []string `json:"keywords"`
}

var ruStopWords = map[string]struct{}{
	"и": {}, "в": {}, "во": {}, "не": {}, "что": {}, "он": {}, "на": {}, "я": {}, "с": {}, "со": {},
	"как": {}, "а": {}, "то": {}, "все": {}, "она": {}, "так": {}, "его": {}, "но": {}, "да": {}, "ты": {},
	"к": {}, "у": {}, "же": {}, "вы": {}, "за": {}, "бы": {}, "по": {}, "только": {}, "ее": {}, "мне": {},
	"было": {}, "вот": {}, "от": {}, "меня": {}, "еще": {}, "нет": {}, "о": {}, "из": {}, "ему": {}, "теперь": {},
	"когда": {}, "даже": {}, "ну": {}, "вдруг": {}, "ли": {}, "если": {}, "уже": {}, "или": {}, "ни": {}, "быть": {},
	"был": {}, "него": {}, "до": {}, "вас": {}, "нибудь": {}, "опять": {}, "уж": {}, "вам": {}, "ведь": {}, "там": {},
	"потом": {}, "себя": {}, "ничего": {}, "ей": {}, "может": {}, "они": {}, "тут": {}, "где": {}, "есть": {}, "надо": {},
	"ней": {}, "для": {}, "мы": {}, "тебя": {}, "их": {}, "чем": {}, "была": {}, "сам": {}, "чтоб": {}, "без": {},
	"будто": {}, "чего": {}, "раз": {}, "тоже": {}, "себе": {}, "под": {}, "будет": {}, "ж": {}, "тогда": {}, "кто": {},
	"этот": {}, "того": {}, "потому": {}, "этого": {}, "какой": {}, "совсем": {}, "ним": {}, "здесь": {}, "этом": {}, "один": {},
	"почти": {}, "мой": {}, "тем": {}, "чтобы": {}, "нее": {}, "сейчас": {}, "были": {}, "куда": {}, "зачем": {}, "всех": {},
	"никогда": {}, "можно": {}, "при": {}, "наконец": {}, "два": {}, "об": {}, "другой": {}, "хоть": {}, "после": {}, "над": {},
	"больше": {}, "тот": {}, "через": {}, "эти": {}, "нас": {}, "про": {}, "всего": {}, "них": {}, "какая": {}, "много": {},
	"разве": {}, "три": {}, "эту": {}, "моя": {}, "впрочем": {}, "хорошо": {}, "свою": {}, "этой": {}, "перед": {}, "иногда": {},
	"лучше": {}, "чуть": {}, "том": {}, "нельзя": {}, "такой": {}, "им": {}, "более": {}, "всегда": {}, "конечно": {}, "всю": {},
	"между": {}, "это": {}, "также": {}, "очень": {}, "который": {}, "которая": {}, "которое": {}, "которые": {},
}

var enStopWords = map[string]struct{}{
	"the": {}, "be": {}, "to": {}, "of": {}, "and": {}, "a": {}, "in": {}, "that": {}, "have": {}, "i": {},
	"it": {}, "for": {}, "not": {}, "on": {}, "with": {}, "he": {}, "as": {}, "you": {}, "do": {}, "at": {},
	"this": {}, "but": {}, "his": {}, "by": {}, "from": {}, "they": {}, "we": {}, "say": {}, "her": {}, "she": {},
	"or": {}, "an": {}, "will": {}, "my": {}, "one": {}, "all": {}, "would": {}, "there": {}, "their": {}, "what": {},
	"so": {}, "up": {}, "out": {}, "if": {}, "about": {}, "who": {}, "get": {}, "which": {}, "go": {}, "me": {},
	"when": {}, "make": {}, "can": {}, "like": {}, "time": {}, "no": {}, "just": {}, "him": {}, "know": {}, "take": {},
	"people": {}, "into": {}, "year": {}, "your": {}, "good": {}, "some": {}, "could": {}, "them": {}, "see": {}, "other": {},
	"than": {}, "then": {}, "now": {}, "look": {}, "only": {}, "come": {}, "its": {}, "over": {}, "think": {}, "also": {},
	"back": {}, "after": {}, "use": {}, "two": {}, "how": {}, "our": {}, "work": {}, "first": {}, "well": {}, "way": {},
	"even": {}, "new": {}, "want": {}, "because": {}, "any": {}, "these": {}, "give": {}, "day": {}, "most": {}, "us": {},
}

func isStopWord(w string) bool {
	if _, ok := ruStopWords[w]; ok {
		return true
	}
	if _, ok := enStopWords[w]; ok {
		return true
	}
	return false
}

func cleanWord(w string) string {
	w = strings.ToLower(strings.TrimSpace(w))
	return strings.TrimFunc(w, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func splitSentences(text string) []string {
	text = strings.ReplaceAll(text, "т.е.", "т_е_")
	text = strings.ReplaceAll(text, "т.д.", "т_д_")
	text = strings.ReplaceAll(text, "т.п.", "т_п_")
	text = strings.ReplaceAll(text, "e.g.", "e_g_")
	text = strings.ReplaceAll(text, "i.e.", "i_e_")

	re := regexp.MustCompile(`([.!?]+(\s+|$))|\n+`)
	indices := re.FindAllStringIndex(text, -1)
	var rawSentences []string
	start := 0
	for _, idx := range indices {
		s := strings.TrimSpace(text[start:idx[0]])
		if len(s) > 0 {
			rawSentences = append(rawSentences, s)
		}
		start = idx[1]
	}
	if start < len(text) {
		s := strings.TrimSpace(text[start:])
		if len(s) > 0 {
			rawSentences = append(rawSentences, s)
		}
	}

	var res []string
	for _, s := range rawSentences {
		s = strings.ReplaceAll(s, "т_е_", "т.е.")
		s = strings.ReplaceAll(s, "т_д_", "т.д.")
		s = strings.ReplaceAll(s, "т_п_", "т.п.")
		s = strings.ReplaceAll(s, "e_g_", "e.g.")
		s = strings.ReplaceAll(s, "i_e_", "i.e.")
		s = strings.TrimSpace(s)
		if len([]rune(s)) >= 10 {
			res = append(res, s)
		}
	}
	return res
}

func extractKeywords(text string, count int) []string {
	words := strings.Fields(text)
	freq := map[string]int{}
	for _, rw := range words {
		w := cleanWord(rw)
		if len([]rune(w)) >= 4 && !isStopWord(w) {
			freq[w]++
		}
	}

	type wordCount struct {
		word  string
		count int
	}
	var list []wordCount
	for w, c := range freq {
		list = append(list, wordCount{word: w, count: c})
	}
	sort.Slice(list, func(i, j int) bool {
		return list[i].count > list[j].count
	})

	var res []string
	for i := 0; i < len(list) && i < count; i++ {
		w := list[i].word
		runes := []rune(w)
		if len(runes) > 0 {
			runes[0] = unicode.ToUpper(runes[0])
			res = append(res, string(runes))
		}
	}
	return res
}

func localSummarize(text string) OllamaResult {
	sentences := splitSentences(text)
	keywords := extractKeywords(text, 5)

	if len(sentences) == 0 {
		return OllamaResult{Summary: text, Keywords: keywords}
	}
	if len(sentences) <= 3 {
		return OllamaResult{Summary: strings.Join(sentences, " "), Keywords: keywords}
	}

	wordFreq := map[string]int{}
	for _, s := range sentences {
		for _, rw := range strings.Fields(s) {
			w := cleanWord(rw)
			if len([]rune(w)) >= 3 && !isStopWord(w) {
				wordFreq[w]++
			}
		}
	}

	type scoredSentence struct {
		index int
		text  string
		score float64
	}
	var scored []scoredSentence
	for i, s := range sentences {
		words := strings.Fields(s)
		if len(words) == 0 {
			continue
		}
		var sScore float64
		for _, rw := range words {
			w := cleanWord(rw)
			if len([]rune(w)) >= 3 && !isStopWord(w) {
				sScore += float64(wordFreq[w])
			}
		}
		norm := math.Pow(float64(len(words)), 0.6)
		if norm > 0 {
			sScore /= norm
		}
		if i == 0 {
			sScore *= 1.3
		} else if i == 1 {
			sScore *= 1.15
		}
		scored = append(scored, scoredSentence{index: i, text: s, score: sScore})
	}

	n := 4
	if len(scored) < n {
		n = len(scored)
	}

	sort.Slice(scored, func(i, j int) bool {
		return scored[i].score > scored[j].score
	})

	top := scored[:n]
	sort.Slice(top, func(i, j int) bool {
		return top[i].index < top[j].index
	})

	var selected []string
	for _, item := range top {
		selected = append(selected, item.text)
	}

	return OllamaResult{
		Summary:  strings.Join(selected, " "),
		Keywords: keywords,
	}
}

func (a *App) CheckOllamaStatus() (bool, string) {
	cfgMu.RLock()
	ollamaURL := cfg.OllamaURL
	cfgMu.RUnlock()
	if ollamaURL == "" {
		return false, "Ollama URL не задан"
	}
	client := &http.Client{Timeout: 1500 * time.Millisecond}
	resp, err := client.Get(ollamaURL + "/api/tags")
	if err != nil {
		return false, fmt.Sprintf("Ollama не запущена (%v)", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		var tags struct {
			Models []struct {
				Name string `json:"name"`
			} `json:"models"`
		}
		if json.NewDecoder(resp.Body).Decode(&tags) == nil && len(tags.Models) > 0 {
			var names []string
			for _, m := range tags.Models {
				names = append(names, m.Name)
			}
			return true, fmt.Sprintf("Ollama активна (модели: %s)", strings.Join(names, ", "))
		}
		return true, "Ollama активна"
	}
	return false, fmt.Sprintf("Ollama вернула код %s", resp.Status)
}

func (a *App) summarizeViaOllama(ollamaURL, ollamaModel, text string) (OllamaResult, error) {
	var res OllamaResult
	if len(text) > 12000 {
		text = text[:12000]
	}
	prompt := fmt.Sprintf("Сделай краткое саммари (3-5 предложений) и 5 ключевых слов через запятую для текста:\n\n%s", text)
	payload := map[string]interface{}{
		"model":  ollamaModel,
		"prompt": prompt,
		"stream": false,
	}
	body, _ := json.Marshal(payload)
	client := &http.Client{Timeout: 120 * time.Second}
	resp, err := client.Post(ollamaURL+"/api/generate", "application/json", bytes.NewReader(body))
	if err != nil {
		return res, fmt.Errorf("не удалось подключиться к Ollama: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		respBody, _ := io.ReadAll(resp.Body)
		var errObj struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(respBody, &errObj) == nil && errObj.Error != "" {
			return res, fmt.Errorf("Ollama ошибка (%d): %s", resp.StatusCode, errObj.Error)
		}
		return res, fmt.Errorf("Ollama вернула статус: %s", resp.Status)
	}
	var parsed struct {
		Response string `json:"response"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return res, fmt.Errorf("некорректный ответ от Ollama")
	}
	parts := strings.Split(parsed.Response, "\n")
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if strings.Contains(strings.ToLower(p), "ключевые слова") || strings.Contains(strings.ToLower(p), "keywords") {
			p = strings.TrimPrefix(strings.ToLower(p), "ключевые слова:")
			p = strings.TrimPrefix(p, "keywords:")
			for _, w := range strings.Split(p, ",") {
				w = strings.TrimSpace(w)
				if w != "" {
					res.Keywords = append(res.Keywords, w)
				}
			}
		} else if res.Summary == "" {
			res.Summary = p
		} else {
			res.Summary += " " + p
		}
	}
	return res, nil
}

func (a *App) SummarizeText(text string) (OllamaResult, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return OllamaResult{}, fmt.Errorf("нет текста для саммари")
	}

	cfgMu.RLock()
	ollamaURL := cfg.OllamaURL
	ollamaModel := cfg.OllamaModel
	cfgMu.RUnlock()

	// 1. Проверяем доступность Ollama
	if ollamaURL != "" {
		client := &http.Client{Timeout: 1200 * time.Millisecond}
		checkResp, err := client.Get(ollamaURL + "/api/tags")
		if err == nil && checkResp.StatusCode == http.StatusOK {
			checkResp.Body.Close()
			if res, err := a.summarizeViaOllama(ollamaURL, ollamaModel, text); err == nil && res.Summary != "" {
				return res, nil
			}
		} else if checkResp != nil {
			checkResp.Body.Close()
		}
	}

	// 2. Автономное локальное саммари
	res := localSummarize(text)
	return res, nil
}

// ---------- Inbox ----------

var inboxFailed sync.Map

func (a *App) inboxWatcher(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cfgMu.RLock()
			watch := cfg.InboxWatch
			dir := cfg.InboxDir
			cfgMu.RUnlock()
			if watch && dir != "" {
				a.scanInbox(dir)
			}
		}
	}
}

func (a *App) scanInbox(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		ext := strings.ToLower(filepath.Ext(name))
		if !containsAny(ext, ".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac", ".opus") {
			continue
		}
		if _, dup := inboxFailed.Load(name); dup {
			continue
		}
		full := filepath.Join(dir, name)
		cfgMu.RLock()
		inboxModel := cfg.Model
		inboxLang := cfg.Language
		inboxFmt := cfg.Format
		inboxBase := cfg.BaseName
		cfgMu.RUnlock()

		res, err := a.StartTranscription(TranscribeRequest{
			Path:     full,
			Model:    inboxModel,
			Language: inboxLang,
			Format:   inboxFmt,
			BaseName: inboxBase,
		})
		if err != nil {
			inboxFailed.Store(name, true)
			a.emit("inbox:error", map[string]string{"file": name, "error": err.Error()})
			continue
		}
		processedDir := filepath.Join(dir, "processed")
		_ = os.MkdirAll(processedDir, 0700)
		_ = os.Rename(full, filepath.Join(processedDir, name))
		a.emit("inbox:done", res)
	}
}

func (a *App) ScanInboxNow() (int, error) {
	cfgMu.RLock()
	dir := cfg.InboxDir
	cfgMu.RUnlock()
	if dir == "" {
		return 0, fmt.Errorf("папка Inbox не настроена")
	}
	count := 0
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if containsAny(ext, ".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac", ".opus") {
			count++
		}
	}
	if count > 0 {
		go a.scanInbox(dir)
	}
	return count, nil
}

func (a *App) ListAudioInDir(dir string) []string {
	dir = filepath.Clean(dir)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if containsAny(ext, ".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac", ".opus") {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	return out
}

func (a *App) HandleDroppedFiles(paths []string) []string {
	var files []string
	for _, p := range paths {
		p = filepath.Clean(p)
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		if info.IsDir() {
			files = append(files, a.ListAudioInDir(p)...)
		} else {
			ext := strings.ToLower(filepath.Ext(p))
			if containsAny(ext, ".mp3", ".wav", ".m4a", ".ogg", ".flac", ".aac", ".opus") {
				files = append(files, p)
			}
		}
	}
	return files
}

// ---------- Системный трей ----------

func (a *App) setupTray() {
	defer func() {
		if r := recover(); r != nil {
			// трей недоступен (например, нет системного индикатора) — приложение продолжает работать
		}
	}()
	systray.Run(func() {
		systray.SetIcon(trayIcon)
		systray.SetTitle("EchoScript")
		systray.SetTooltip("EchoScript — локальная транскрибация")

		mShow := systray.AddMenuItem("Показать окно", "Открыть главное окно")
		mQuit := systray.AddMenuItem("Выход", "Закрыть приложение")

		go func() {
			for {
				select {
				case <-mShow.ClickedCh:
					wruntime.WindowShow(a.ctx)
				case <-mQuit.ClickedCh:
					systray.Quit()
					wruntime.Quit(a.ctx)
					return
				}
			}
		}()
	}, func() {})
}

// ---------- Жизненный цикл приложения ----------

type App struct {
	ctx       context.Context
	audioBase string
}

func NewApp() *App {
	return &App{}
}

func (a *App) startup(ctx context.Context) {
	a.ctx = ctx
	loadConfig()

	if err := a.startAudioServer(ctx); err != nil {
		fmt.Println("Не удалось запустить аудиосервер:", err)
	}

	go a.inboxWatcher(ctx)
	go a.setupTray()
	go a.Bootstrap()
}

func (a *App) shutdown(ctx context.Context) {
	// Принудительно останавливаем активную запись с микрофона
	recMu.Lock()
	if rec != nil && rec.cmd != nil && rec.cmd.Process != nil {
		_ = rec.cmd.Process.Kill()
		rec = nil
	}
	recMu.Unlock()

	// Принудительно завершаем активные процессы whisper-cli и ffmpeg
	activeMu.Lock()
	for _, c := range activeCmds {
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
	}
	activeCmds = nil
	activeMu.Unlock()

	// Завершаем кастомные хуки
	hookMu.Lock()
	cmds := hookCmds
	hookCmds = nil
	hookMu.Unlock()
	for _, c := range cmds {
		if c != nil && c.Process != nil {
			_ = c.Process.Kill()
		}
	}
}

// ---------- Вспомогательная переменная для доступа к хешам ----------

var aApp = &App{}

// ---------- Делегаты для экспорта в JS (Wails биндит только методы *App) ----------

func (a *App) DetectEnvironment() EnvInfo {
	return DetectEnvironment()
}

func (a *App) GetSystemInfo() SystemInfo {
	return GetSystemInfo()
}

// ---------- Методы выбора файлов (Go-обёртки для вызова из JS) ----------

func (a *App) SelectFile() (string, error) {
	return wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{
		Title: "Выберите аудиофайл",
		Filters: []wruntime.FileFilter{
			{DisplayName: "Аудио", Pattern: "*.mp3;*.wav;*.m4a;*.ogg;*.flac;*.aac;*.opus"},
		},
	})
}

func (a *App) SelectMultipleFiles() ([]string, error) {
	return wruntime.OpenMultipleFilesDialog(a.ctx, wruntime.OpenDialogOptions{
		Title: "Выберите аудиофайлы",
		Filters: []wruntime.FileFilter{
			{DisplayName: "Аудио", Pattern: "*.mp3;*.wav;*.m4a;*.ogg;*.flac;*.aac;*.opus"},
		},
	})
}

func (a *App) SelectDirectory() (string, error) {
	return wruntime.OpenDirectoryDialog(a.ctx, wruntime.OpenDialogOptions{
		Title: "Выберите папку",
	})
}

// ---------- Перекодирование видео в MP3 ----------

type TranscodeResult struct {
	Success    bool   `json:"success"`
	InputPath  string `json:"inputPath"`
	OutputPath string `json:"outputPath"`
	FileName   string `json:"fileName"`
	FileSize   int64  `json:"fileSize"`
	Duration   string `json:"duration"`
}

func (a *App) SelectVideoFile() (string, error) {
	return wruntime.OpenFileDialog(a.ctx, wruntime.OpenDialogOptions{
		Title: "Выберите видеофайл для конвертации в MP3",
		Filters: []wruntime.FileFilter{
			{DisplayName: "Видеофайлы", Pattern: "*.mp4;*.mkv;*.avi;*.mov;*.webm;*.flv;*.wmv;*.m4v;*.ts;*.mpeg;*.mpg"},
			{DisplayName: "Все файлы", Pattern: "*.*"},
		},
	})
}

func (a *App) ConvertVideoToMP3(videoPath string) (TranscodeResult, error) {
	videoPath = strings.TrimSpace(videoPath)
	if videoPath == "" {
		return TranscodeResult{}, fmt.Errorf("путь к видеофайлу не указан")
	}
	fi, err := os.Stat(videoPath)
	if err != nil {
		return TranscodeResult{}, fmt.Errorf("видеофайл не найден: %w", err)
	}
	if fi.IsDir() {
		return TranscodeResult{}, fmt.Errorf("указанный путь является директорией")
	}
	if fi.Size() == 0 {
		return TranscodeResult{}, fmt.Errorf("видеофайл пуст")
	}

	ffmpegPath, err := getFFmpegPath()
	if err != nil {
		return TranscodeResult{}, fmt.Errorf("ffmpeg не найден: %w", err)
	}

	cfgMu.RLock()
	saveDir := cfg.SaveDir
	cfgMu.RUnlock()
	if saveDir == "" {
		saveDir = filepath.Dir(videoPath)
	}
	_ = os.MkdirAll(saveDir, 0700)

	baseName := strings.TrimSuffix(filepath.Base(videoPath), filepath.Ext(videoPath))
	baseName = sanitizeBaseName(baseName)
	if baseName == "" {
		baseName = "video_audio"
	}

	outputPath := filepath.Join(saveDir, baseName+".mp3")
	if _, statErr := os.Stat(outputPath); statErr == nil || outputPath == videoPath {
		outputPath = filepath.Join(saveDir, nextBaseName(saveDir, baseName)+".mp3")
	}

	parentCtx := a.ctx
	if parentCtx == nil {
		parentCtx = context.Background()
	}
	ctx, cancel := context.WithTimeout(parentCtx, 30*time.Minute)
	defer cancel()

	cmd := exec.CommandContext(ctx, ffmpegPath,
		"-y",
		"-i", videoPath,
		"-vn",
		"-c:a", "libmp3lame",
		"-b:a", "192k",
		outputPath,
	)

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return TranscodeResult{}, fmt.Errorf("не удалось получить stderr: %w", err)
	}

	unreg := a.registerCmd(cmd)
	defer unreg()

	if err := cmd.Start(); err != nil {
		return TranscodeResult{}, fmt.Errorf("ошибка запуска ffmpeg: %w", err)
	}

	scanner := bufio.NewScanner(stderrPipe)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	scanner.Split(func(data []byte, atEOF bool) (advance int, token []byte, err error) {
		if atEOF && len(data) == 0 {
			return 0, nil, nil
		}
		for i, b := range data {
			if b == '\r' || b == '\n' {
				if b == '\r' && i+1 < len(data) && data[i+1] == '\n' {
					return i + 2, data[:i], nil
				}
				return i + 1, data[:i], nil
			}
		}
		if atEOF {
			return len(data), data, nil
		}
		return 0, nil, nil
	})

	durationRe := regexp.MustCompile(`Duration:\s*(\d{2}):(\d{2}):(\d{2}\.\d+)`)
	timeRe := regexp.MustCompile(`time=\s*(\d{2}):(\d{2}):(\d{2}\.\d+)`)
	speedRe := regexp.MustCompile(`speed=\s*([\d\.]+x)`)

	var totalSecs float64
	var curSecs float64
	var stderrBuf bytes.Buffer
	var lastSpeed string

	for scanner.Scan() {
		line := scanner.Text()
		stderrBuf.WriteString(line + "\n")

		if totalSecs == 0 {
			if dm := durationRe.FindStringSubmatch(line); dm != nil {
				h, _ := strconv.Atoi(dm[1])
				m, _ := strconv.Atoi(dm[2])
				s, _ := strconv.ParseFloat(dm[3], 64)
				totalSecs = float64(h*3600+m*60) + s
			}
		}

		if sm := speedRe.FindStringSubmatch(line); sm != nil {
			lastSpeed = sm[1]
		}

		if tm := timeRe.FindStringSubmatch(line); tm != nil {
			h, _ := strconv.Atoi(tm[1])
			m, _ := strconv.Atoi(tm[2])
			s, _ := strconv.ParseFloat(tm[3], 64)
			curSecs = float64(h*3600+m*60) + s

			pct := 0
			if totalSecs > 0 {
				pct = int(math.Min(100, math.Max(0, (curSecs/totalSecs)*100)))
			}
			if a.ctx != nil {
				wruntime.EventsEmit(a.ctx, "transcode:progress", map[string]interface{}{
					"percent": pct,
					"time":    fmt.Sprintf("%02d:%02d", int(curSecs)/60, int(curSecs)%60),
					"total":   fmt.Sprintf("%02d:%02d", int(totalSecs)/60, int(totalSecs)%60),
					"speed":   lastSpeed,
				})
			}
		}
	}

	if err := cmd.Wait(); err != nil {
		outErr := strings.TrimSpace(stderrBuf.String())
		if strings.Contains(outErr, "Output file does not contain any stream") || strings.Contains(outErr, "does not contain any stream") {
			return TranscodeResult{}, fmt.Errorf("в видеофайле не обнаружена звуковая дорожка")
		}
		if len(outErr) > 300 {
			outErr = outErr[len(outErr)-300:]
		}
		return TranscodeResult{}, fmt.Errorf("ошибка конвертации ffmpeg: %s", outErr)
	}

	outFi, err := os.Stat(outputPath)
	if err != nil || outFi.Size() == 0 {
		return TranscodeResult{}, fmt.Errorf("выходной MP3 файл не был создан или пуст")
	}

	durStr := ""
	if totalSecs > 0 {
		durStr = fmt.Sprintf("%02d:%02d", int(totalSecs)/60, int(totalSecs)%60)
	}

	if a.ctx != nil {
		wruntime.EventsEmit(a.ctx, "transcode:progress", map[string]interface{}{
			"percent": 100,
			"time":    durStr,
			"total":   durStr,
			"speed":   "1x",
		})
	}

	res := TranscodeResult{
		Success:    true,
		InputPath:  videoPath,
		OutputPath: outputPath,
		FileName:   filepath.Base(outputPath),
		FileSize:   outFi.Size(),
		Duration:   durStr,
	}

	entry := ConvertedAudio{
		ID:          fmt.Sprintf("conv_%d", time.Now().UnixNano()),
		BaseName:    baseName,
		FileName:    filepath.Base(outputPath),
		FilePath:    outputPath,
		SourceVideo: videoPath,
		Date:        time.Now().Format("2006-01-02 15:04"),
		FileSize:    outFi.Size(),
		Duration:    durStr,
		Transcribed: false,
		Exists:      true,
	}
	addConvertedAudio(entry)

	if a.ctx != nil {
		wruntime.EventsEmit(a.ctx, "converted:updated", entry)
	}

	return res, nil
}

// ---------- Хранилище сконвертированных аудио ----------

type ConvertedAudio struct {
	ID          string `json:"id"`
	BaseName    string `json:"baseName"`
	FileName    string `json:"fileName"`
	FilePath    string `json:"filePath"`
	SourceVideo string `json:"sourceVideo"`
	Date        string `json:"date"`
	FileSize    int64  `json:"fileSize"`
	Duration    string `json:"duration"`
	Transcribed bool   `json:"transcribed"`
	Exists      bool   `json:"exists"`
}

type ConvertedFile struct {
	Entries []ConvertedAudio `json:"entries"`
}

var convMu sync.RWMutex

func convertedAudioPath() string {
	return filepath.Join(configDir(), "converted_audio.json")
}

func addConvertedAudio(entry ConvertedAudio) {
	convMu.Lock()
	defer convMu.Unlock()

	var cf ConvertedFile
	data, err := os.ReadFile(convertedAudioPath())
	if err == nil {
		_ = json.Unmarshal(data, &cf)
	}

	var filtered []ConvertedAudio
	for _, e := range cf.Entries {
		if e.FilePath != entry.FilePath {
			filtered = append(filtered, e)
		}
	}
	cf.Entries = append([]ConvertedAudio{entry}, filtered...)
	if len(cf.Entries) > 200 {
		cf.Entries = cf.Entries[:200]
	}
	data, _ = json.MarshalIndent(cf, "", "  ")
	_ = os.WriteFile(convertedAudioPath(), data, 0600)
}

func (a *App) GetConvertedAudios() []ConvertedAudio {
	convMu.RLock()
	defer convMu.RUnlock()

	var cf ConvertedFile
	data, err := os.ReadFile(convertedAudioPath())
	if err == nil {
		_ = json.Unmarshal(data, &cf)
	}

	for i := range cf.Entries {
		if fi, err := os.Stat(cf.Entries[i].FilePath); err == nil && !fi.IsDir() {
			cf.Entries[i].Exists = true
			if cf.Entries[i].FileSize == 0 {
				cf.Entries[i].FileSize = fi.Size()
			}
		} else {
			cf.Entries[i].Exists = false
		}
	}
	return cf.Entries
}

func (a *App) DeleteConvertedAudio(id string, deleteFile bool) error {
	convMu.Lock()
	defer convMu.Unlock()

	var cf ConvertedFile
	data, err := os.ReadFile(convertedAudioPath())
	if err != nil {
		return nil
	}
	_ = json.Unmarshal(data, &cf)

	var targetPath string
	var remaining []ConvertedAudio
	for _, e := range cf.Entries {
		if e.ID == id || e.FilePath == id {
			targetPath = e.FilePath
		} else {
			remaining = append(remaining, e)
		}
	}
	cf.Entries = remaining
	data, _ = json.MarshalIndent(cf, "", "  ")
	_ = os.WriteFile(convertedAudioPath(), data, 0600)

	if deleteFile && targetPath != "" {
		_ = os.Remove(targetPath)
	}

	if a.ctx != nil {
		wruntime.EventsEmit(a.ctx, "converted:updated", nil)
	}
	return nil
}

func (a *App) MarkConvertedAudioTranscribed(filePath string) {
	convMu.Lock()
	defer convMu.Unlock()

	var cf ConvertedFile
	data, err := os.ReadFile(convertedAudioPath())
	if err != nil {
		return
	}
	if err := json.Unmarshal(data, &cf); err != nil {
		return
	}

	changed := false
	cleanTarget := filepath.Clean(filePath)
	for i := range cf.Entries {
		if cf.Entries[i].FilePath == filePath || filepath.Clean(cf.Entries[i].FilePath) == cleanTarget {
			cf.Entries[i].Transcribed = true
			changed = true
		}
	}

	if changed {
		data, _ = json.MarshalIndent(cf, "", "  ")
		_ = os.WriteFile(convertedAudioPath(), data, 0600)
		if a.ctx != nil {
			wruntime.EventsEmit(a.ctx, "converted:updated", nil)
		}
	}
}

func (a *App) GetSaveDir() string {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg.SaveDir
}

func (a *App) OpenSaveDir() error {
	cfgMu.RLock()
	dir := cfg.SaveDir
	cfgMu.RUnlock()
	if dir == "" {
		return fmt.Errorf("папка сохранения не задана")
	}
	_, err := a.OpenInFolder(dir)
	return err
}


