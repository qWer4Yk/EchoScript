package main

import (
	"context"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
)

func TestLocalSummarize(t *testing.T) {
	// Test empty text
	resEmpty := localSummarize("")
	if resEmpty.Summary != "" {
		t.Errorf("Expected empty summary for empty text, got %q", resEmpty.Summary)
	}

	// Test Russian text
	ruText := `Искусственный интеллект активно развивается в последние годы.
Нейронные сети используются для распознавания речи, генерации текста и анализа изображений.
Локальные модели машинного обучения позволяют пользователям сохранять приватность данных.
Приложение EchoScript обеспечивает локальную транскрибацию аудиофайлов без отправки данных в облако.
Благодаря этому пользователи могут быть уверены в полной безопасности своей информации.
Оптимизация алгоритмов позволяет запускать нейросети даже на обычных домашних компьютерах.`

	resRu := localSummarize(ruText)
	if resRu.Summary == "" {
		t.Fatalf("Expected non-empty summary for Russian text")
	}
	if len(resRu.Keywords) == 0 {
		t.Fatalf("Expected keywords for Russian text")
	}
	t.Logf("Russian summary: %s", resRu.Summary)
	t.Logf("Russian keywords: %v", resRu.Keywords)

	// Test English text
	enText := `Speech recognition has made tremendous progress over the last decade.
Local artificial intelligence models allow users to process sensitive data on their own machines.
EchoScript runs Whisper models locally without any cloud dependency.
Fast inference and high accuracy make it suitable for lectures and meetings transcription.`

	resEn := localSummarize(enText)
	if resEn.Summary == "" {
		t.Fatalf("Expected non-empty summary for English text")
	}
	if len(resEn.Keywords) == 0 {
		t.Fatalf("Expected keywords for English text")
	}
	t.Logf("English summary: %s", resEn.Summary)
	t.Logf("English keywords: %v", resEn.Keywords)
}

func TestCheckOllamaStatus(t *testing.T) {
	app := &App{}
	ok, msg := app.CheckOllamaStatus()
	t.Logf("CheckOllamaStatus result: ok=%v, msg=%s", ok, msg)
	if msg == "" {
		t.Errorf("Expected non-empty status message")
	}
}

func TestDownloadModelAlreadyInstalled(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	app := &App{}
	// Create a dummy model file in modelsDir()
	dir := modelsDir()
	_ = os.MkdirAll(dir, 0755)
	dummyPath := filepath.Join(dir, "ggml-tiny.bin")
	created := false
	if _, err := os.Stat(dummyPath); os.IsNotExist(err) {
		err = os.WriteFile(dummyPath, []byte("dummy-weights"), 0644)
		if err != nil {
			t.Fatalf("Failed to create dummy model: %v", err)
		}
		created = true
		defer os.Remove(dummyPath)
	}

	ok, err := app.DownloadModel("tiny")
	if err != nil {
		t.Fatalf("DownloadModel failed: %v", err)
	}
	if !ok {
		t.Fatalf("Expected true for already installed model")
	}
	_ = created
}

func TestSummarizeFallbackWhenOllamaOffline(t *testing.T) {
	app := &App{}
	// Even if Ollama is not running, SummarizeText should NOT return error.
	// It should seamlessly return a local summary!
	text := `Локальная обработка данных гарантирует конфиденциальность.
Пользователи могут транскрибировать аудиозаписи прямо на своем компьютере.
Для этого используются оптимизированные веса Whisper.`

	res, err := app.SummarizeText(text)
	if err != nil {
		t.Fatalf("SummarizeText failed with error: %v", err)
	}
	if res.Summary == "" {
		t.Fatalf("Expected non-empty summary from fallback")
	}
	if !strings.Contains(res.Summary, "Локальная обработка") {
		t.Errorf("Expected summary to contain original sentence, got %s", res.Summary)
	}
	t.Logf("Fallback summary: %s", res.Summary)
	t.Logf("Fallback keywords: %v", res.Keywords)
}

func TestConvertVideoToMP3_Validation(t *testing.T) {
	app := &App{}
	// Empty path
	_, err := app.ConvertVideoToMP3("")
	if err == nil {
		t.Errorf("Expected error for empty path, got nil")
	}

	// Non-existent path
	_, err = app.ConvertVideoToMP3("/path/to/non_existent_video.mp4")
	if err == nil {
		t.Errorf("Expected error for non-existent video, got nil")
	}
}

func TestConvertVideoToMP3_Success(t *testing.T) {
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		t.Skip("ffmpeg not available in PATH")
	}

	tmpDir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", tmpDir)

	saveDir := filepath.Join(tmpDir, "out")
	cfgMu.Lock()
	prevCfg := cfg
	cfg.SaveDir = saveDir
	cfgMu.Unlock()
	defer func() {
		cfgMu.Lock()
		cfg = prevCfg
		cfgMu.Unlock()
	}()

	dummyVideo := filepath.Join(tmpDir, "sample.mp4")
	genCmd := exec.Command("ffmpeg", "-y", "-f", "lavfi", "-i", "anullsrc=r=16000:cl=mono", "-t", "1", "-c:a", "aac", dummyVideo)
	if out, err := genCmd.CombinedOutput(); err != nil {
		t.Fatalf("Failed to generate sample mp4: %v (%s)", err, string(out))
	}

	app := &App{}
	res, err := app.ConvertVideoToMP3(dummyVideo)
	if err != nil {
		t.Fatalf("ConvertVideoToMP3 failed: %v", err)
	}

	if !res.Success {
		t.Errorf("Expected Success=true")
	}
	if !strings.HasSuffix(res.OutputPath, ".mp3") {
		t.Errorf("Expected output path with .mp3 suffix, got %s", res.OutputPath)
	}
	if res.FileSize <= 0 {
		t.Errorf("Expected non-zero file size, got %d", res.FileSize)
	}
	t.Logf("Transcode success: %s (size=%d bytes, duration=%s)", res.OutputPath, res.FileSize, res.Duration)
}

func TestWhisperSegmentParsing(t *testing.T) {
	segmentRe := regexp.MustCompile(`\[(\d{2}):(\d{2}):(\d{2})[.,](\d{3})\s*-->\s*(\d{2}):(\d{2}):(\d{2})[.,](\d{3})\]\s*(.*)`)

	tests := []struct {
		line       string
		wantEndSec float64
		wantText   string
	}{
		{
			line:       "[00:00:00.000 --> 00:00:05.120]   Здравствуйте, уважаемые коллеги.",
			wantEndSec: 5.12,
			wantText:   "Здравствуйте, уважаемые коллеги.",
		},
		{
			line:       "[00:01:23.450 --> 00:01:28.900]   Тестирование прогресса транскрибации.",
			wantEndSec: 88.9,
			wantText:   "Тестирование прогресса транскрибации.",
		},
		{
			line:       "[01:05:10,000 --> 01:05:15,500]   Длинная часовая лекция.",
			wantEndSec: 3915.5,
			wantText:   "Длинная часовая лекция.",
		},
	}

	for _, tc := range tests {
		m := segmentRe.FindStringSubmatch(tc.line)
		if m == nil {
			t.Fatalf("Failed to match segment line: %s", tc.line)
		}
		endH, _ := strconv.Atoi(m[5])
		endM, _ := strconv.Atoi(m[6])
		endS, _ := strconv.Atoi(m[7])
		endMs, _ := strconv.Atoi(m[8])
		curSec := float64(endH*3600+endM*60+endS) + float64(endMs)/1000.0
		text := strings.TrimSpace(m[9])

		if math.Abs(curSec-tc.wantEndSec) > 0.001 {
			t.Errorf("EndSec mismatch: got %f, want %f", curSec, tc.wantEndSec)
		}
		if text != tc.wantText {
			t.Errorf("Text mismatch: got %q, want %q", text, tc.wantText)
		}
	}
}

func TestConvertedAudioStorage(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	app := &App{}
	testID := "test_conv_123"
	testFile := filepath.Join(os.TempDir(), "test_converted_lecture.mp3")
	_ = os.WriteFile(testFile, []byte("fake mp3 data"), 0644)
	defer os.Remove(testFile)

	entry := ConvertedAudio{
		ID:          testID,
		BaseName:    "Тестовая лекция",
		FileName:    "test_converted_lecture.mp3",
		FilePath:    testFile,
		SourceVideo: "/tmp/source_lecture.mp4",
		Date:        "2026-09-27 20:30",
		FileSize:    13,
		Duration:    "01:30",
		Transcribed: false,
		Exists:      true,
	}

	addConvertedAudio(entry)

	list := app.GetConvertedAudios()
	var found *ConvertedAudio
	for _, item := range list {
		if item.ID == testID {
			found = &item
			break
		}
	}
	if found == nil {
		t.Fatalf("Expected to find converted audio with ID %s", testID)
	}
	if !found.Exists {
		t.Errorf("Expected Exists=true for existing file")
	}
	if found.Transcribed {
		t.Errorf("Expected Transcribed=false initially")
	}

	// Mark transcribed
	app.MarkConvertedAudioTranscribed(testFile)
	listAfter := app.GetConvertedAudios()
	var foundAfter *ConvertedAudio
	for _, item := range listAfter {
		if item.ID == testID {
			foundAfter = &item
			break
		}
	}
	if foundAfter == nil || !foundAfter.Transcribed {
		t.Errorf("Expected Transcribed=true after MarkConvertedAudioTranscribed")
	}

	// Delete from list (without deleting file)
	err := app.DeleteConvertedAudio(testID, false)
	if err != nil {
		t.Errorf("DeleteConvertedAudio failed: %v", err)
	}
	listFinal := app.GetConvertedAudios()
	for _, item := range listFinal {
		if item.ID == testID {
			t.Errorf("Item %s should have been deleted", testID)
		}
	}
}

func TestSanitizeHelpers(t *testing.T) {
	if got := sanitizeBaseName("  Lection: 1/2*?  "); got != "Lection 12" {
		t.Errorf("Unexpected sanitizeBaseName result: %q", got)
	}
	if got := sanitizeBaseName("   "); got != "Запись" {
		t.Errorf("Expected fallback name for blank input, got %q", got)
	}
	if got := sanitizeLanguage("ru"); got != "ru" {
		t.Errorf("Expected ru, got %q", got)
	}
	if got := sanitizeLanguage("de"); got != "auto" {
		t.Errorf("Expected auto for unsupported lang, got %q", got)
	}
}

func TestSegmentsToSRTAndVTT(t *testing.T) {
	segs := []Segment{
		{StartMs: 0, EndMs: 1500, Text: "Привет"},
		{StartMs: 2000, EndMs: 4250, Text: "Мир"},
	}
	srt := segmentsToSRT(segs)
	if !strings.Contains(srt, "1\n00:00:00,000 --> 00:00:01,500\nПривет") {
		t.Errorf("Invalid SRT output:\n%s", srt)
	}
	vtt := segmentsToVTT(segs)
	if !strings.HasPrefix(vtt, "WEBVTT\n\n") || !strings.Contains(vtt, "00:00:02.000 --> 00:00:04.250\nМир") {
		t.Errorf("Invalid VTT output:\n%s", vtt)
	}
}

func TestAudioServerConcurrency(t *testing.T) {
	tmpDir := t.TempDir()
	audioFile := filepath.Join(tmpDir, "clip.wav")
	if err := os.WriteFile(audioFile, []byte("RIFFmockwav"), 0644); err != nil {
		t.Fatalf("Failed to write mock audio: %v", err)
	}

	app := NewApp()
	if _, err := app.GetAudioURL(audioFile); err == nil {
		t.Fatalf("Expected error when audio server is not started")
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := app.startAudioServer(ctx); err != nil {
		t.Fatalf("startAudioServer failed: %v", err)
	}

	url, err := app.GetAudioURL(audioFile)
	if err != nil {
		t.Fatalf("GetAudioURL failed: %v", err)
	}

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _ = app.GetAudioURL(audioFile)
			resp, err := http.Get(url)
			if err != nil {
				t.Errorf("GET %s failed: %v", url, err)
				return
			}
			_, _ = io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Errorf("Expected 200 OK, got %d", resp.StatusCode)
			}
		}()
	}
	wg.Wait()
}

func TestHistoryConcurrency(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	app := NewApp()

	var wg sync.WaitGroup
	for i := 0; i < 12; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			addHistory("Лекция "+strconv.Itoa(idx), "/tmp/a.mp3", 100+idx)
			_ = app.GetHistory()
		}(i)
	}
	wg.Wait()

	entries := app.GetHistory()
	if len(entries) != 12 {
		t.Errorf("Expected 12 history entries, got %d", len(entries))
	}
}

func TestHandleDroppedFiles(t *testing.T) {
	tmpDir := t.TempDir()
	mp3 := filepath.Join(tmpDir, "a.mp3")
	txt := filepath.Join(tmpDir, "notes.txt")
	_ = os.WriteFile(mp3, []byte("x"), 0644)
	_ = os.WriteFile(txt, []byte("y"), 0644)

	app := NewApp()
	got := app.HandleDroppedFiles([]string{tmpDir, filepath.Join(tmpDir, "missing.mp3")})
	if len(got) != 1 || got[0] != mp3 {
		t.Errorf("Expected [%s], got %v", mp3, got)
	}
}

func TestSaveSettingsSanitization(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	cfgMu.Lock()
	prev := cfg
	cfgMu.Unlock()
	defer func() {
		cfgMu.Lock()
		cfg = prev
		cfgMu.Unlock()
	}()

	app := NewApp()
	ok, err := app.SaveSettings(Config{
		SaveDir:  t.TempDir(),
		BaseName: "Bad/Name:Test",
		Language: "unsupported",
		Format:   "invalid",
		Variant:  "invalid",
		Threads:  999,
	})
	if err != nil || !ok {
		t.Fatalf("SaveSettings failed: ok=%v err=%v", ok, err)
	}
	got := app.GetConfig()
	if got.BaseName != "BadNameTest" || got.Language != "auto" || got.Format != "txt" || got.Variant != "cpu" || got.Threads != 0 {
		t.Errorf("Unexpected sanitized config: %+v", got)
	}
}


