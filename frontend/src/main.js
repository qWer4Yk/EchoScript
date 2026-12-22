import {
    DetectEnvironment, GetSystemInfo, GetConfig, SaveSettings, OpenInFolder,
    StartTranscription, SaveSegments, GetHistory, SearchHistory, LoadSegments,
    GetAudioURL, StartRecording, StopRecording, SummarizeText, ScanInboxNow,
    ListAudioInDir, HandleDroppedFiles, DownloadModel, ListModelsInfo,
    DeleteModel, VerifyModelsNow, ReinstallWhisper, CheckOllamaStatus,
    SelectFile, SelectMultipleFiles, SelectDirectory,
    SelectVideoFile, ConvertVideoToMP3,
    GetConvertedAudios, DeleteConvertedAudio, MarkConvertedAudioTranscribed,
    GetSaveDir, OpenSaveDir
} from '../wailsjs/go/main/App.js';

// ---------- Утилиты ----------
const $ = (sel) => document.querySelector(sel);
const $$ = (sel) => document.querySelectorAll(sel);

function formatTime(sec) {
    if (!isFinite(sec)) sec = 0;
    const m = Math.floor(sec / 60);
    const s = Math.floor(sec % 60);
    return `${String(m).padStart(2, '0')}:${String(s).padStart(2, '0')}`;
}

function formatSize(bytes) {
    if (bytes < 1024) return bytes + ' B';
    if (bytes < 1048576) return (bytes / 1024).toFixed(1) + ' KB';
    if (bytes < 1073741824) return (bytes / 1048576).toFixed(1) + ' MB';
    return (bytes / 1073741824).toFixed(2) + ' GB';
}

function basename(path) {
    return path.split(/[\\/]/).pop();
}

// ---------- Состояние ----------
const state = {
    currentFile: null,
    segments: [],
    queue: [],
    processing: false,
    recording: false,
    editing: false,
    view: 'new',
    lastResult: null,
    installedModels: [],
    selectedVideo: null,
    lastConvertedAudio: null,
    transcoding: false,
    convertedAudios: [],
    historyTab: 'all',
};

const ALL_MODELS = ['tiny', 'base', 'small', 'medium', 'large-v3', 'large-v3-turbo'];
const VIDEO_EXTS = ['.mp4', '.mkv', '.avi', '.mov', '.webm', '.flv', '.wmv', '.m4v', '.ts', '.mpeg', '.mpg'];

// ---------- Инициализация ----------
document.addEventListener('DOMContentLoaded', init);

async function init() {
    bindButtons();
    bindKeyboard();
    bindEvents();
    initVolumeControl();
    initWaveform();
    await loadSettings();
    await initEnvironment();
    await updateTranscodeSaveDir();
    await loadConvertedAudios();
    await renderHistory();
    applyTheme(localStorage.getItem('theme') || 'dark');
}

function bindEvents() {
    window.runtime.EventsOn('bootstrap:progress', onBootstrap);
    window.runtime.EventsOn('transcribe:progress', onTxProgress);
    window.runtime.EventsOn('transcribe:done', onTxDone);
    window.runtime.EventsOn('model:progress', onModelProgress);
    window.runtime.EventsOn('summary:ready', onSummaryReady);
    window.runtime.EventsOn('inbox:done', onInboxDone);
    window.runtime.EventsOn('inbox:error', onInboxError);
    window.runtime.EventsOn('transcode:progress', onTranscodeProgress);
    window.runtime.EventsOn('converted:updated', async () => {
        await loadConvertedAudios();
        await renderHistory();
    });
}

// ---------- Окружение и системная информация ----------
async function initEnvironment() {
    try {
        const [env, sys] = await Promise.all([DetectEnvironment(), GetSystemInfo()]);
        state.installedModels = env.models || [];
        $('#sys-cpu').textContent = `CPU: ${sys.cpuName || sys.threads + ' ядер'}`;
        $('#sys-ram').textContent = `RAM: ${sys.ramGb} GB`;
        fillModelSelects(state.installedModels);
        updateModelPanel(state.installedModels);
    } catch (e) {
        $('#model-hint').textContent = 'Не удалось определить окружение: ' + e;
    }
}

function updateDownloadButtonState() {
    const dl = $('#download-select');
    const btn = $('#btn-download');
    if (!dl || !btn) return;
    const selected = dl.value;
    const isInstalled = (state.installedModels || []).includes(selected);
    if (isInstalled) {
        btn.disabled = true;
        btn.textContent = '✓ Уже установлена';
        btn.title = `Модель "${selected}" уже скачана и установлена на диске`;
        btn.classList.add('btn-installed');
    } else {
        btn.disabled = false;
        btn.textContent = '⬇ Скачать';
        btn.title = `Скачать модель "${selected}"`;
        btn.classList.remove('btn-installed');
    }
}

function fillModelSelects(installed) {
    state.installedModels = installed || [];
    const sel = $('#model-select');
    const currentSel = sel ? sel.value : '';
    if (sel) {
        sel.innerHTML = '';
        for (const m of ALL_MODELS) {
            const isInst = state.installedModels.includes(m);
            const opt = document.createElement('option');
            opt.value = m;
            opt.textContent = isInst ? `${m} ✓ (установлена)` : `${m} (не установлена)`;
            sel.appendChild(opt);
        }
        if (state.installedModels.includes(currentSel)) {
            sel.value = currentSel;
        } else if (state.installedModels.length > 0) {
            sel.value = state.installedModels[0];
        }
    }

    const dl = $('#download-select');
    if (dl) {
        const currentDl = dl.value;
        dl.innerHTML = '';
        for (const m of ALL_MODELS) {
            const isInst = state.installedModels.includes(m);
            const opt = document.createElement('option');
            opt.value = m;
            opt.textContent = isInst ? `${m} ✓ (установлена)` : m;
            dl.appendChild(opt);
        }
        const uninstalled = ALL_MODELS.find(m => !state.installedModels.includes(m));
        if (currentDl && ALL_MODELS.includes(currentDl)) {
            dl.value = currentDl;
        } else if (uninstalled) {
            dl.value = uninstalled;
        } else if (ALL_MODELS.length > 0) {
            dl.value = ALL_MODELS[0];
        }
    }

    updateDownloadButtonState();
}

function updateModelPanel(installed) {
    state.installedModels = installed || [];
    const badge = $('#model-badge');
    const hint = $('#model-hint');
    if (state.installedModels.length === 0) {
        badge.textContent = 'нет модели';
        hint.textContent = 'Скачайте модель для начала работы. Рекомендуем "base" для старта.';
        $('#download-row').classList.remove('hidden');
        updateDownloadButtonState();
        return;
    }
    const sel = $('#model-select');
    const curModel = sel && sel.value ? sel.value : state.installedModels[0];
    const isCurInstalled = state.installedModels.includes(curModel);
    badge.textContent = isCurInstalled ? curModel : state.installedModels[0];
    hint.textContent = `Установлено моделей: ${state.installedModels.length}. Всё работает локально.`;
    $('#download-row').classList.remove('hidden');
    updateDownloadButtonState();
}

// ---------- Навигация ----------
function setView(view) {
    state.view = view;
    $$('.nav-item').forEach(b => b.classList.toggle('active', b.dataset.view === view));
    $('#workspace').classList.toggle('hidden', view !== 'new' && view !== 'history');
    $('#settings-view').classList.toggle('hidden', view !== 'settings');
    if (view === 'settings') refreshSettingsModels();
}

// ---------- Выбор файлов ----------
const AUDIO_FILTERS = [{ DisplayName: 'Аудио', Pattern: '*.mp3;*.wav;*.m4a;*.ogg;*.flac;*.aac;*.opus' }];

async function pickFile(multiple) {
    try {
        let paths;
        if (multiple) {
            paths = await SelectMultipleFiles();
        } else {
            paths = await SelectFile();
        }
        
        // Если пользователь отменил выбор — paths будет пустой строкой или null
        if (!paths || (typeof paths === 'string' && paths.trim() === '') || 
            (Array.isArray(paths) && paths.length === 0)) {
            return;
        }
        
        // SelectFile возвращает строку, SelectMultipleFiles — массив
        if (typeof paths === 'string') {
            paths = [paths];
        }
        
        handleFiles(paths);
    } catch (e) {
        setStatus('Ошибка выбора файла: ' + e);
    }
}

function handleFiles(paths) {
    if (paths.length === 0) return;
    const firstExt = '.' + basename(paths[0]).split('.').pop().toLowerCase();
    if (paths.length === 1 && VIDEO_EXTS.includes(firstExt)) {
        setVideoFile(paths[0]);
        setStatus(`Выбрано видео: ${basename(paths[0])}. Нажмите "Конвертировать в MP3" в меню справа.`);
        return;
    }
    if (paths.length === 1) {
        setSingleFile(paths[0]);
    } else {
        state.queue = paths.map(p => ({ path: p, status: 'pending' }));
        renderQueue();
        $('#queue-panel').classList.remove('hidden');
        setSingleFile(paths[0]);
    }
}

function setSingleFile(path) {
    state.currentFile = path;
    state.segments = [];
    state.lastResult = null;
    state.editing = false;
    $('#file-name').textContent = basename(path);
    $('#file-status').textContent = 'готово к транскрибации';
    $('#dropzone').classList.add('hidden');
    $('#transcript').classList.remove('hidden');
    $('#transcript-text').innerHTML = '';
    $('#result-actions').classList.add('hidden');
    $('#tprogress-fill').style.width = '0%';
    $('#tprogress-text').textContent = '0%';
    $('#btn-start').disabled = false;
    $('#btn-new-file')?.classList.remove('hidden');
    $('#summary-box').textContent = 'Саммари появится здесь после транскрибации или по кнопке ниже.';
    $('#summary-box').classList.add('muted');
    $('#keywords-box').innerHTML = '<span class="chip ghost">нет ключевых слов</span>';
    setStatus('');
    loadAudio(path);
}

async function loadAudio(path) {
    try {
        const url = await GetAudioURL(path);
        const audio = playerGet();
        audio.src = url;
    } catch (e) {
        setStatus('Не удалось открыть аудио: ' + e);
    }
}

// ---------- Очередь ----------
function renderQueue() {
    const list = $('#queue-list');
    list.innerHTML = '';
    $('#queue-count').textContent = `(${state.queue.length})`;
    state.queue.forEach(item => {
        const li = document.createElement('li');
        const name = document.createElement('span');
        name.className = 'q-name';
        name.textContent = basename(item.path);
        const st = document.createElement('span');
        st.className = 'q-status st-' + item.status;
        st.textContent = statusLabel(item.status);
        li.appendChild(name);
        li.appendChild(st);
        list.appendChild(li);
    });
}

function statusLabel(s) {
    return { pending: 'в очереди', processing: 'обработка', done: 'готово', error: 'ошибка' }[s] || s;
}

async function processQueue() {
    if (state.processing) return;
    while (true) {
        const next = state.queue.find(q => q.status === 'pending');
        if (!next) {
            setStatus('Очередь завершена');
            return;
        }
        next.status = 'processing';
        renderQueue();
        setSingleFile(next.path);
        const ok = await runTranscription(next.path);
        next.status = ok ? 'done' : 'error';
        renderQueue();
    }
}

// ---------- Транскрибация ----------
async function runTranscription(path) {
    if (state.processing) {
        setStatus('Уже идёт транскрибация');
        return false;
    }
    state.processing = true;
    $('#btn-start').disabled = true;
    const btnNew = $('#btn-new-file');
    if (btnNew) btnNew.disabled = true;
    const btnResNew = $('#btn-res-new-file');
    if (btnResNew) btnResNew.disabled = true;
    const btnMic = $('#btn-mic');
    if (btnMic) btnMic.disabled = true;

    startTxProgressTracker();
    initLiveTranscriptionUI();

    const req = {
        Path: path,
        Model: $('#model-select').value,
        Language: $('#lang-select').value,
        Format: $('#format-select').value,
        Translate: $('#mode-select').value === 'tr',
        BaseName: $('#base-name').value || 'Лекция',
    };

    try {
        const result = await StartTranscription(req);
        stopTxProgressTracker(100);
        state.lastResult = result;
        renderResult(result);
        setStatus('Готово: ' + result.base);
        $('#file-status').textContent = 'готово: ' + result.base;
        return true;
    } catch (e) {
        stopTxProgressTracker();
        setStatus('Ошибка: ' + e);
        $('#file-status').textContent = 'ошибка транскрибации';
        return false;
    } finally {
        stopTxProgressTracker();
        state.processing = false;
        state.liveStreaming = false;
        $('#btn-start').disabled = false;
        if (btnNew) {
            btnNew.disabled = false;
            btnNew.classList.remove('hidden');
        }
        if (btnResNew) btnResNew.disabled = false;
        if (btnMic) btnMic.disabled = false;
    }
}

function startClicked() {
    if (state.queue.length > 0) {
        processQueue();
    } else if (state.currentFile) {
        runTranscription(state.currentFile);
    } else {
        setStatus('Сначала выберите файл');
    }
}

// ---------- Отслеживание прогресса транскрибации в реальном времени ----------

let currentTxPct = 0;
let targetTxPct = 0;
let lastCurTime = '00:00';
let lastTotalTime = '00:00';
let txProgressTimer = null;

function initLiveTranscriptionUI() {
    state.liveStreaming = true;
    $('#result-actions').classList.add('hidden');
    const container = $('#transcript-text');
    if (container) {
        container.innerHTML = `
            <div class="live-transcribe-box">
                <div class="live-header">
                    <span class="live-pulse"></span>
                    <span class="live-title">Транскрибация в реальном времени</span>
                    <span id="live-time-indicator" class="live-time muted">00:00 / 00:00</span>
                </div>
                <div id="live-stream-list" class="live-stream-list">
                    <div id="live-stream-placeholder" class="live-placeholder muted">Инициализация Whisper и загрузка модели... Первые распознанные фразы появятся здесь.</div>
                </div>
            </div>`;
    }
}

function appendLiveSegment(timeStr, text) {
    if (!text || !text.trim()) return;
    const placeholder = $('#live-stream-placeholder');
    if (placeholder) {
        placeholder.remove();
    }
    const list = $('#live-stream-list');
    if (!list) return;

    const row = document.createElement('div');
    row.className = 'seg live-seg';

    const tm = document.createElement('span');
    tm.className = 'seg-time';
    tm.textContent = timeStr || '·';

    const tx = document.createElement('span');
    tx.className = 'seg-text';
    tx.textContent = text.trim();

    row.appendChild(tm);
    row.appendChild(tx);
    list.appendChild(row);
    row.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
}

function setTranscriptionProgress(pct, curTimeStr, totalTimeStr) {
    pct = Math.min(100, Math.max(0, Math.round(pct)));
    state.txProgress = pct;
    if (curTimeStr) lastCurTime = curTimeStr;
    if (totalTimeStr && totalTimeStr !== '00:00') lastTotalTime = totalTimeStr;

    const fill = $('#tprogress-fill');
    if (fill) fill.style.width = pct + '%';

    const hasTime = lastTotalTime && lastTotalTime !== '00:00';
    const timeInfo = hasTime ? ` (${lastCurTime} / ${lastTotalTime})` : '';

    const txt = $('#tprogress-text');
    if (txt) txt.textContent = pct + '%' + timeInfo;

    const statusMsg = hasTime
        ? `Транскрибация: ${pct}% • Обработано: ${lastCurTime} из ${lastTotalTime}`
        : `Транскрибация: ${pct}%`;
    setStatus(statusMsg);

    const fs = $('#file-status');
    if (fs) {
        fs.textContent = hasTime
            ? `${lastCurTime} / ${lastTotalTime} (${pct}%)`
            : `транскрибация: ${pct}%`;
    }

    const liveIndicator = $('#live-time-indicator');
    if (liveIndicator && hasTime) {
        liveIndicator.textContent = `${lastCurTime} / ${lastTotalTime} (${pct}%)`;
    }
}

function startTxProgressTracker() {
    currentTxPct = 0;
    targetTxPct = 0;
    lastCurTime = '00:00';
    lastTotalTime = '00:00';
    setTranscriptionProgress(0, '00:00', '00:00');

    if (txProgressTimer) clearInterval(txProgressTimer);
    txProgressTimer = setInterval(() => {
        if (!state.processing) {
            clearInterval(txProgressTimer);
            txProgressTimer = null;
            return;
        }
        if (currentTxPct < targetTxPct) {
            const diff = targetTxPct - currentTxPct;
            const step = diff <= 5 ? diff : (diff <= 15 ? 5 : Math.ceil(diff / 3));
            currentTxPct = Math.min(targetTxPct, currentTxPct + step);
            setTranscriptionProgress(currentTxPct);
        }
    }, 200);
}

function stopTxProgressTracker(finalPct) {
    if (txProgressTimer) {
        clearInterval(txProgressTimer);
        txProgressTimer = null;
    }
    if (typeof finalPct === 'number') {
        currentTxPct = finalPct;
        targetTxPct = finalPct;
        setTranscriptionProgress(finalPct, lastTotalTime, lastTotalTime);
    }
}

function onTxProgress(ev) {
    const pct = Math.round(ev.percent || 0);
    const curTime = ev.currentTime || '';
    const totalTime = ev.totalTime || '';
    const text = ev.text || '';

    targetTxPct = Math.max(targetTxPct, pct);
    if (curTime) lastCurTime = curTime;
    if (totalTime && totalTime !== '00:00') lastTotalTime = totalTime;

    setTranscriptionProgress(Math.max(currentTxPct, targetTxPct), lastCurTime, lastTotalTime);

    if (text) {
        appendLiveSegment(curTime, text);
    }

    if (pct >= 100) {
        stopTxProgressTracker(100);
    }
}

async function onTxDone(result) {
    renderResult(result);
    await loadConvertedAudios();
    await renderHistory();
}

function renderResult(result) {
    state.segments = result.segs || [];
    const box = $('#transcript-text');
    box.innerHTML = '';
    if (state.segments.length === 0) {
        const p = document.createElement('div');
        p.className = 'plain-text';
        p.textContent = result.text || '(пусто)';
        box.appendChild(p);
    } else {
        state.segments.forEach((seg, i) => box.appendChild(renderSegment(seg, i)));
    }
    $('#result-actions').classList.remove('hidden');
    $('#btn-new-file')?.classList.remove('hidden');
}

function renderSegment(seg, index) {
    const row = document.createElement('div');
    row.className = 'seg';
    row.dataset.index = index;
    row.dataset.startMs = seg.startMs;

    const spk = document.createElement('span');
    spk.className = 'seg-spk';
    spk.textContent = seg.speaker || '·';
    spk.title = 'Клик — сменить диктора';
    spk.addEventListener('click', (e) => { e.stopPropagation(); cycleSpeaker(index, spk); });

    const tm = document.createElement('span');
    tm.className = 'seg-time';
    tm.textContent = formatTime(seg.startMs / 1000);

    const tx = document.createElement('span');
    tx.className = 'seg-text';
    tx.textContent = seg.text;

    row.appendChild(spk);
    row.appendChild(tm);
    row.appendChild(tx);
    row.addEventListener('click', () => seekTo(seg.startMs / 1000, index));
    return row;
}

function cycleSpeaker(index, el) {
    const order = ['', 'A', 'B', 'C'];
    const cur = state.segments[index].speaker || '';
    const next = order[(order.indexOf(cur) + 1) % order.length];
    state.segments[index].speaker = next;
    el.textContent = next || '·';
    el.className = 'seg-spk' + (next ? ' spk-' + next : '');
    saveCurrentSegments();
}

async function saveCurrentSegments() {
    if (!state.lastResult) return;
    try {
        await SaveSegments(state.lastResult.base, state.segments);
    } catch (e) { /* тихо */ }
}

// ---------- Редактирование ----------
function toggleEdit() {
    state.editing = !state.editing;
    $('#transcript-text').classList.toggle('editing', state.editing);
    $$('#transcript-text .seg-text').forEach(el => {
        el.contentEditable = state.editing;
    });
    $('#btn-edit').textContent = state.editing ? '💾 Сохранить правки' : '✏️ Редактировать';
    if (!state.editing) commitEdits();
}

function commitEdits() {
    $$('#transcript-text .seg').forEach(row => {
        const i = Number(row.dataset.index);
        const tx = row.querySelector('.seg-text');
        if (state.segments[i]) state.segments[i].text = tx.textContent;
    });
    saveCurrentSegments();
}

// ---------- Кнопки результата ----------
async function openResultFolder() {
    if (!state.lastResult) return;
    try { await OpenInFolder(state.lastResult.outFile); } catch (e) { setStatus('' + e); }
}

function copyResultText() {
    const text = state.segments.length
        ? state.segments.map(s => s.text).join('\n')
        : (state.lastResult ? state.lastResult.text : '');
    navigator.clipboard.writeText(text).then(
        () => setStatus('Скопировано в буфер'),
        () => setStatus('Не удалось скопировать')
    );
}

// ---------- Плеер и управление громкостью ----------
let audioEl = null;
let savedVolume = 1.0;
let prevNonZeroVolume = 1.0;

function playerGet() {
    if (!audioEl) {
        audioEl = new Audio();
        audioEl.volume = savedVolume;
        audioEl.addEventListener('timeupdate', onTimeUpdate);
        audioEl.addEventListener('loadedmetadata', onLoadedMeta);
        audioEl.addEventListener('ended', () => { $('#play-btn').textContent = '▶'; });
    }
    return audioEl;
}

function initVolumeControl() {
    const stored = localStorage.getItem('echoscript_vol');
    if (stored !== null) {
        const val = parseFloat(stored);
        if (!isNaN(val) && val >= 0 && val <= 1) {
            savedVolume = val;
            if (val > 0) prevNonZeroVolume = val;
        }
    }

    const a = playerGet();
    a.volume = savedVolume;
    updateVolumeUI(savedVolume);

    const slider = $('#vol-slider');
    if (slider) {
        slider.addEventListener('input', (e) => {
            const val = parseFloat(e.target.value);
            setVolume(val, true);
        });
    }

    const btn = $('#vol-btn');
    if (btn) {
        btn.addEventListener('click', () => {
            const current = playerGet().volume;
            if (current > 0) {
                prevNonZeroVolume = current;
                setVolume(0, true);
            } else {
                setVolume(prevNonZeroVolume > 0 ? prevNonZeroVolume : 0.8, true);
            }
        });
    }

    const control = $('#vol-control');
    if (control) {
        control.addEventListener('wheel', (e) => {
            e.preventDefault();
            const step = e.deltaY < 0 ? 0.05 : -0.05;
            setVolume(playerGet().volume + step, true);
        }, { passive: false });
    }
}

function setVolume(vol, persist = true) {
    vol = Math.max(0, Math.min(1, Math.round(vol * 100) / 100));
    const a = playerGet();
    a.volume = vol;
    savedVolume = vol;
    if (vol > 0) {
        prevNonZeroVolume = vol;
    }
    updateVolumeUI(vol);
    if (persist) {
        localStorage.setItem('echoscript_vol', vol.toString());
    }
}

function updateVolumeUI(vol) {
    const slider = $('#vol-slider');
    if (slider) slider.value = vol;

    const valTxt = $('#vol-val');
    if (valTxt) valTxt.textContent = Math.round(vol * 100) + '%';

    const btn = $('#vol-btn');
    if (btn) {
        if (vol === 0) {
            btn.textContent = '🔇';
            btn.title = 'Включить звук';
        } else if (vol < 0.5) {
            btn.textContent = '🔉';
            btn.title = 'Выключить звук';
        } else {
            btn.textContent = '🔊';
            btn.title = 'Выключить звук';
        }
    }
}

function togglePlay() {
    const a = playerGet();
    if (!a.src) return;
    if (a.paused) { a.play(); $('#play-btn').textContent = '⏸'; }
    else { a.pause(); $('#play-btn').textContent = '▶'; }
}

function onLoadedMeta() {
    $('#time').textContent = `00:00 / ${formatTime(playerGet().duration)}`;
}

function onTimeUpdate() {
    const a = playerGet();
    const cur = a.currentTime || 0;
    const dur = a.duration || 0;
    $('#time').textContent = `${formatTime(cur)} / ${formatTime(dur)}`;
    const pct = dur ? (cur / dur) * 100 : 0;
    $('#player-progress .progress-fill').style.width = pct + '%';
    $('#player-progress .progress-knob').style.left = pct + '%';
    highlightSegment(cur * 1000);
}

function seekTo(sec, index) {
    const a = playerGet();
    if (a.src) { a.currentTime = sec; a.play(); $('#play-btn').textContent = '⏸'; }
    highlightSegment(sec * 1000, index);
}

function highlightSegment(ms, forceIndex) {
    let active = -1;
    if (forceIndex !== undefined) active = forceIndex;
    else {
        for (let i = 0; i < state.segments.length; i++) {
            const s = state.segments[i];
            if (ms >= s.startMs && ms <= s.endMs) { active = i; break; }
        }
    }
    $$('#transcript-text .seg').forEach((row, i) => {
        row.classList.toggle('active', i === active);
    });
    if (active >= 0) {
        const row = $(`#transcript-text .seg[data-index="${active}"]`);
        if (row) row.scrollIntoView({ block: 'nearest', behavior: 'smooth' });
    }
    updateWaveformPlayhead(ms);
}

// ---------- Waveform ----------
const WAVE_BARS = 72;
function initWaveform() {
    const wf = $('#waveform');
    wf.innerHTML = '';
    for (let i = 0; i < WAVE_BARS; i++) {
        const bar = document.createElement('div');
        bar.className = 'wave-bar';
        const h = 20 + Math.abs(Math.sin(i * 0.7)) * 60;
        bar.style.height = h + 'px';
        wf.appendChild(bar);
    }
    wf.addEventListener('click', (e) => {
        const rect = wf.getBoundingClientRect();
        const ratio = (e.clientX - rect.left) / rect.width;
        const a = playerGet();
        if (a.duration) seekTo(ratio * a.duration);
    });
}

function updateWaveformPlayhead(ms) {
    const a = playerGet();
    if (!a.duration) return;
    const ratio = (ms / 1000) / a.duration;
    const bars = $$('#waveform .wave-bar');
    const lit = Math.floor(ratio * bars.length);
    bars.forEach((b, i) => b.classList.toggle('played', i <= lit));
}

// ---------- Микрофон ----------
async function toggleRecording() {
    if (!state.recording) {
        try {
            const name = await StartRecording();
            state.recording = true;
            $('#btn-mic').textContent = '⏹ Остановить';
            $('#btn-mic').classList.add('rec-on');
            setStatus('Идёт запись: ' + name);
        } catch (e) {
            setStatus('Не удалось начать запись: ' + e);
        }
    } else {
        try {
            const path = await StopRecording();
            state.recording = false;
            $('#btn-mic').textContent = '🎙 Запись';
            $('#btn-mic').classList.remove('rec-on');
            setStatus('Запись сохранена');
            setSingleFile(path);
        } catch (e) {
            setStatus('Ошибка остановки записи: ' + e);
        }
    }
}

// ---------- Саммари ----------
async function summarize() {
    const text = state.segments.length
        ? state.segments.map(s => s.text).join('\n')
        : (state.lastResult ? state.lastResult.text : '');
    if (!text) { setStatus('Нет текста для саммари'); return; }
    $('#summary-box').textContent = 'Генерация саммари…';
    try {
        const res = await SummarizeText(text);
        onSummaryReady(res);
    } catch (e) {
        $('#summary-box').textContent = 'Ошибка: ' + e;
    }
}

function onSummaryReady(res) {
    $('#summary-box').textContent = res.summary || 'Не удалось получить саммари';
    $('#summary-box').classList.remove('muted');
    const box = $('#keywords-box');
    box.innerHTML = '';
    (res.keywords || []).forEach(k => {
        const chip = document.createElement('span');
        chip.className = 'chip real';
        chip.textContent = k;
        box.appendChild(chip);
    });
    if (!(res.keywords || []).length) {
        box.innerHTML = '<span class="chip ghost">нет ключевых слов</span>';
    }
}

// ---------- История ----------
async function renderHistory(filter) {
    try {
        const list = $('#history-list');
        if (!list) return;
        list.innerHTML = '';

        const tab = state.historyTab || 'all';
        let textItems = [];
        let audioItems = [];

        if (tab === 'all' || tab === 'texts') {
            const rawTexts = filter ? await SearchHistory(filter) : await GetHistory();
            textItems = (rawTexts || []).map(h => ({ ...h, type: 'text' }));
        }

        if (tab === 'all' || tab === 'audios') {
            const rawAudios = state.convertedAudios || [];
            audioItems = rawAudios.filter(a => {
                if (!filter) return true;
                const f = filter.toLowerCase();
                return (a.baseName && a.baseName.toLowerCase().includes(f)) ||
                       (a.fileName && a.fileName.toLowerCase().includes(f)) ||
                       (a.filePath && a.filePath.toLowerCase().includes(f));
            }).map(a => ({ ...a, type: 'audio' }));
        }

        let combined = [];
        if (tab === 'all') {
            combined = [...textItems, ...audioItems];
            combined.sort((a, b) => {
                const da = a.date || '';
                const db = b.date || '';
                return db.localeCompare(da);
            });
        } else if (tab === 'texts') {
            combined = textItems;
        } else if (tab === 'audios') {
            combined = audioItems;
        }

        const empty = $('#history-empty');
        if (empty) {
            empty.style.display = combined.length ? 'none' : 'block';
            if (!combined.length) {
                if (tab === 'audios') {
                    empty.textContent = 'Нет сконвертированных аудиозаписей';
                } else if (tab === 'texts') {
                    empty.textContent = 'Нет сохранённых текстов транскрибации';
                } else {
                    empty.textContent = 'Пока пусто. Здесь появятся записи и аудио';
                }
            }
        }

        combined.forEach(item => {
            const li = document.createElement('li');
            li.className = 'history-item ' + (item.type === 'audio' ? 'h-audio' : 'h-text');

            const topRow = document.createElement('div');
            topRow.className = 'h-top';

            const name = document.createElement('span');
            name.className = 'h-name';
            name.textContent = item.type === 'audio'
                ? (item.baseName || item.fileName || basename(item.filePath))
                : item.base;
            name.title = item.type === 'audio' ? item.filePath : item.base;
            topRow.appendChild(name);

            const badge = document.createElement('span');
            badge.className = 'h-badge ' + (item.type === 'audio' ? 'audio' : 'txt');
            badge.textContent = item.type === 'audio' ? 'MP3' : 'Текст';
            topRow.appendChild(badge);

            li.appendChild(topRow);

            const meta = document.createElement('div');
            meta.className = 'h-meta';

            const dt = document.createElement('span');
            dt.className = 'h-date';
            dt.textContent = item.date || '';
            meta.appendChild(dt);

            if (item.type === 'audio') {
                const subMeta = document.createElement('span');
                const isMissing = item.exists === false;
                subMeta.className = 'h-audio-status ' + (isMissing ? 'missing' : (item.transcribed ? 'ok' : 'pending'));
                subMeta.textContent = isMissing ? 'удалён' : (item.transcribed ? 'транскрибирован' : 'не транскрибирован');
                meta.appendChild(subMeta);
            }

            li.appendChild(meta);

            if (item.type === 'audio') {
                li.addEventListener('click', () => {
                    if (item.exists !== false) {
                        selectAudioForTranscription(item.filePath);
                    } else {
                        setStatus('Файл был перемещён или удалён с диска: ' + item.filePath);
                    }
                });
            } else {
                li.addEventListener('click', () => loadFromHistory(item));
            }

            list.appendChild(li);
        });
    } catch (e) {
        console.error('Error rendering history:', e);
    }
}

async function loadFromHistory(h) {
    setView('new');
    $('#file-name').textContent = h.base;
    $('#file-status').textContent = 'загружено из истории';
    const segs = await LoadSegments(h.base);
    state.segments = segs || [];
    state.lastResult = { base: h.base, text: '', segs };
    renderResult(state.lastResult);
    $('#dropzone').classList.add('hidden');
    $('#transcript').classList.remove('hidden');
    $('#btn-new-file')?.classList.remove('hidden');
}

// ---------- Настройки ----------
async function checkOllama() {
    const statusEl = $('#set-ollama-status');
    if (statusEl) statusEl.textContent = 'Проверка…';
    try {
        const [ok, msg] = await CheckOllamaStatus();
        if (statusEl) {
            statusEl.textContent = (ok ? '🟢 ' : '⚪ ') + msg;
            statusEl.className = ok ? 'ollama-status ok' : 'ollama-status offline';
        }
    } catch (e) {
        if (statusEl) {
            statusEl.textContent = 'Ошибка: ' + e;
            statusEl.className = 'ollama-status offline';
        }
    }
}

async function loadSettings() {
    try {
        const c = await GetConfig();
        $('#set-savedir').value = c.saveDir || '';
        $('#set-basename').value = c.baseName || 'Лекция';
        $('#set-lang').value = c.language || 'ru';
        $('#set-format').value = c.format || 'txt';
        $('#set-threads').value = c.threads || 0;
        $('#set-variant').value = c.variant || 'cpu';
        $('#set-ollama-url').value = c.ollamaUrl || '';
        $('#set-ollama-model').value = c.ollamaModel || '';
        $('#set-ollama-auto').checked = !!c.ollamaAuto;
        $('#set-inbox').value = c.inboxDir || '';
        $('#set-inbox-watch').checked = !!c.inboxWatch;
        $('#set-hook').value = c.hookCmd || '';
        $('#base-name').value = c.baseName || 'Лекция';
        $('#lang-select').value = c.language || 'ru';
        $('#format-select').value = c.format || 'txt';
        $('#save-dir-label').textContent = c.saveDir || '';
        await updateTranscodeSaveDir();
        checkOllama();
    } catch (e) { /* тихо */ }
}

async function saveSettings() {
    const c = {
        SaveDir: $('#set-savedir').value,
        BaseName: $('#set-basename').value,
        Language: $('#set-lang').value,
        Format: $('#set-format').value,
        Threads: Number($('#set-threads').value) || 0,
        Variant: $('#set-variant').value,
        OllamaURL: $('#set-ollama-url').value,
        OllamaModel: $('#set-ollama-model').value,
        OllamaAuto: $('#set-ollama-auto').checked,
        InboxDir: $('#set-inbox').value,
        InboxWatch: $('#set-inbox-watch').checked,
        HookCmd: $('#set-hook').value,
        Model: $('#model-select').value || '',
    };
    try {
        await SaveSettings(c);
        setStatus('Настройки сохранены');
        $('#save-dir-label').textContent = c.SaveDir;
        await updateTranscodeSaveDir();
    } catch (e) {
        setStatus('Ошибка сохранения: ' + e);
    }
}

async function changeSaveDir() {
    try {
        const dir = await SelectDirectory();
        if (dir) { $('#set-savedir').value = dir; }
    } catch (e) { setStatus('' + e); }
}

async function changeInboxDir() {
    try {
        const dir = await SelectDirectory();
        if (dir) { $('#set-inbox').value = dir; }
    } catch (e) { setStatus('' + e); }
}

async function refreshSettingsModels() {
    try {
        const models = await ListModelsInfo();
        const list = $('#set-models');
        list.innerHTML = '';
        if (!models.length) {
            list.innerHTML = '<li class="muted">Модели не установлены</li>';
            return;
        }
        models.forEach(m => {
            const li = document.createElement('li');
            const nm = document.createElement('span');
            nm.textContent = `${m.name} — ${formatSize(m.size)}`;
            const del = document.createElement('button');
            del.textContent = 'удалить';
            del.addEventListener('click', async () => {
                await DeleteModel(m.name);
                refreshSettingsModels();
                initEnvironment();
            });
            li.appendChild(nm);
            li.appendChild(del);
            list.appendChild(li);
        });
    } catch (e) { /* тихо */ }
}

async function runInboxNow() {
    try {
        const n = await ScanInboxNow();
        setStatus(n ? `Inbox: найдено файлов — ${n}` : 'Inbox пуст');
    } catch (e) { setStatus('' + e); }
}

async function verifyNow() {
    try {
        const r = await VerifyModelsNow();
        setStatus(r);
    } catch (e) { setStatus('' + e); }
}

async function reinstallNow() {
    setStatus('Переустанавливаю движок…');
    try {
        await ReinstallWhisper();
        setStatus('Движок переустановлен');
    } catch (e) { setStatus('' + e); }
}

// ---------- Перекодирование видео в MP3 ----------

function onTranscodeProgress(ev) {
    const pct = Math.round(ev.percent || 0);
    const fill = $('#transcode-progress-fill');
    if (fill) fill.style.width = pct + '%';
    const status = $('#transcode-status');
    if (status) {
        let msg = `Конвертация: ${pct}%`;
        if (ev.time && ev.total) {
            msg += ` (${ev.time} / ${ev.total})`;
        }
        if (ev.speed) {
            msg += ` · ${ev.speed}`;
        }
        status.textContent = msg;
    }
}

function setVideoFile(path) {
    state.selectedVideo = path;
    const nameEl = $('#video-file-name');
    const sizeEl = $('#video-file-size');
    const infoBox = $('#video-file-info');
    const btnStart = $('#btn-start-transcode');
    if (nameEl) nameEl.textContent = basename(path);
    if (sizeEl) sizeEl.textContent = path;
    if (infoBox) infoBox.classList.remove('hidden');
    if (btnStart) btnStart.disabled = false;
    $('#transcode-result-row')?.classList.add('hidden');
    const status = $('#transcode-status');
    if (status) status.textContent = 'Готово к конвертации';
}

async function chooseVideo() {
    try {
        const path = await SelectVideoFile();
        if (!path || (typeof path === 'string' && path.trim() === '')) return;
        setVideoFile(path);
    } catch (e) {
        const status = $('#transcode-status');
        if (status) status.textContent = 'Ошибка выбора: ' + e;
    }
}

function clearVideo() {
    state.selectedVideo = null;
    $('#video-file-info')?.classList.add('hidden');
    const btnStart = $('#btn-start-transcode');
    if (btnStart) btnStart.disabled = true;
    $('#transcode-result-row')?.classList.add('hidden');
    $('#transcode-progress-bar')?.classList.add('hidden');
    const status = $('#transcode-status');
    if (status) status.textContent = '';
}

async function startTranscode() {
    if (!state.selectedVideo || state.transcoding) return;
    state.transcoding = true;
    const btnSelect = $('#btn-select-video');
    const btnClear = $('#btn-clear-video');
    const btnStart = $('#btn-start-transcode');
    const pbar = $('#transcode-progress-bar');
    const pfill = $('#transcode-progress-fill');
    const status = $('#transcode-status');

    if (btnSelect) btnSelect.disabled = true;
    if (btnClear) btnClear.disabled = true;
    if (btnStart) btnStart.disabled = true;
    if (pbar) pbar.classList.remove('hidden');
    if (pfill) pfill.style.width = '0%';
    if (status) status.textContent = 'Запуск конвертации…';
    $('#transcode-result-row')?.classList.add('hidden');

    try {
        const res = await ConvertVideoToMP3(state.selectedVideo);
        state.lastConvertedAudio = res.outputPath;
        if (pfill) pfill.style.width = '100%';
        if (status) status.textContent = `✓ Готово: ${res.fileName} (${formatSize(res.fileSize)})`;
        $('#transcode-result-row')?.classList.remove('hidden');

        await loadConvertedAudios();
        await renderHistory();

        const autoTx = $('#check-auto-transcribe')?.checked;
        setSingleFile(res.outputPath);
        setView('new');

        if (autoTx) {
            setStatus('Аудио извлечено из видео! Начинаем транскрибацию…');
            runTranscription(res.outputPath);
        } else {
            setStatus('Аудио успешно извлечено в MP3. Готово к транскрибации.');
        }
    } catch (e) {
        if (status) status.textContent = 'Ошибка: ' + e;
        setStatus('Ошибка перекодирования: ' + e);
    } finally {
        state.transcoding = false;
        if (btnSelect) btnSelect.disabled = false;
        if (btnClear) btnClear.disabled = false;
        if (btnStart) btnStart.disabled = false;
    }
}

async function updateTranscodeSaveDir() {
    try {
        const dir = await GetSaveDir();
        const lbl = $('#transcode-savedir-label');
        if (lbl) {
            lbl.textContent = dir || '—';
            lbl.title = dir || '';
        }
    } catch (e) { /* тихо */ }
}

async function loadConvertedAudios() {
    try {
        const items = await GetConvertedAudios();
        state.convertedAudios = items || [];
        renderConvertedAudios();
    } catch (e) {
        console.error('Error loading converted audios:', e);
    }
}

function renderConvertedAudios() {
    const list = $('#conv-list');
    const badge = $('#conv-count');
    if (!list) return;
    const items = state.convertedAudios || [];
    if (badge) badge.textContent = items.length;

    if (!items.length) {
        list.innerHTML = '<div class="conv-empty muted">Пока нет сохранённых аудио</div>';
        return;
    }

    list.innerHTML = '';
    items.forEach(item => {
        const div = document.createElement('div');
        div.className = 'conv-item';

        const rowTop = document.createElement('div');
        rowTop.className = 'conv-row-top';

        const icon = document.createElement('span');
        icon.className = 'conv-icon';
        icon.textContent = '🎵';

        const name = document.createElement('span');
        name.className = 'conv-name';
        name.textContent = item.baseName || item.fileName || basename(item.filePath);
        name.title = item.filePath;

        rowTop.appendChild(icon);
        rowTop.appendChild(name);
        div.appendChild(rowTop);

        const meta = document.createElement('div');
        meta.className = 'conv-meta';

        if (item.date) {
            const dt = document.createElement('span');
            dt.textContent = item.date;
            meta.appendChild(dt);
        }
        if (item.fileSize > 0) {
            const sz = document.createElement('span');
            sz.textContent = formatSize(item.fileSize);
            meta.appendChild(sz);
        }

        const tag = document.createElement('span');
        const isMissing = item.exists === false;
        tag.className = 'conv-tag ' + (isMissing ? 'missing' : (item.transcribed ? 'done' : 'ready'));
        tag.textContent = isMissing ? 'Файл удалён' : (item.transcribed ? '✓ Готово' : 'Ожидает');
        meta.appendChild(tag);
        div.appendChild(meta);

        const actions = document.createElement('div');
        actions.className = 'conv-actions';

        const btnTx = document.createElement('button');
        btnTx.className = 'conv-btn-transcribe';
        btnTx.textContent = item.transcribed ? 'Повторить' : '▶ Транскрибировать';
        btnTx.disabled = isMissing;
        btnTx.addEventListener('click', (e) => {
            e.stopPropagation();
            selectAudioForTranscription(item.filePath);
        });
        actions.appendChild(btnTx);

        const btnFolder = document.createElement('button');
        btnFolder.className = 'btn-icon-tiny';
        btnFolder.textContent = '📂';
        btnFolder.title = 'Показать в папке';
        btnFolder.addEventListener('click', (e) => {
            e.stopPropagation();
            OpenInFolder(item.filePath);
        });
        actions.appendChild(btnFolder);

        const btnDel = document.createElement('button');
        btnDel.className = 'conv-btn-del';
        btnDel.textContent = '🗑';
        btnDel.title = 'Удалить из списка';
        btnDel.addEventListener('click', async (e) => {
            e.stopPropagation();
            if (confirm(`Удалить «${item.baseName || item.fileName}» из списка?`)) {
                await DeleteConvertedAudio(item.id, false);
                await loadConvertedAudios();
                await renderHistory();
            }
        });
        actions.appendChild(btnDel);

        div.appendChild(actions);
        list.appendChild(div);
    });
}

async function selectAudioForTranscription(filePath) {
    if (!filePath) return;
    try {
        state.lastConvertedAudio = filePath;
        setSingleFile(filePath);
        setView('new');
        setStatus(`Выбран сконвертированный файл: ${basename(filePath)}. Нажмите «Начать транскрибацию»`);
    } catch (e) {
        setStatus(`Ошибка загрузки аудио: ${e}`);
    }
}

// ---------- Скачивание модели ----------
async function downloadSelectedModel() {
    const name = $('#download-select').value;
    if (!name) return;
    if ((state.installedModels || []).includes(name)) {
        setStatus(`Модель "${name}" уже скачана и установлена`);
        updateDownloadButtonState();
        return;
    }
    setStatus('Скачиваю модель ' + name + '…');
    $('#btn-download').disabled = true;
    try {
        await DownloadModel(name);
        setStatus('Модель ' + name + ' установлена');
        await initEnvironment();
    } catch (e) {
        setStatus('Ошибка скачивания: ' + e);
    } finally {
        updateDownloadButtonState();
    }
}

function onModelProgress(ev) {
    $('#download-progress').textContent = Math.round(ev.percent || 0) + '%';
}

// ---------- Bootstrap оверлей ----------
function onBootstrap(ev) {
    const ov = $('#overlay');
    if (ev.stage === 'done') {
        ov.classList.add('hidden');
        initEnvironment();
        return;
    }
    if (ev.stage === 'error') {
        $('#overlay-text').textContent = ev.message;
        $('#overlay-skip').classList.remove('hidden');
        return;
    }
    ov.classList.remove('hidden');
    $('#overlay-text').textContent = ev.message || ev.stage;
    $('#overlay-fill').style.width = (ev.percent || 0) + '%';
    $('#overlay-pct').textContent = Math.round(ev.percent || 0) + '%';
}

function skipOverlay() {
    $('#overlay').classList.add('hidden');
}

// ---------- Inbox события ----------
function onInboxDone(result) {
    renderHistory();
    setStatus('Inbox: обработано ' + result.base);
}

function onInboxError(ev) {
    setStatus(`Inbox ошибка (${ev.file}): ${ev.error}`);
}

// ---------- Тема ----------
function applyTheme(theme) {
    document.body.classList.toggle('light', theme === 'light');
    $('#btn-theme').textContent = theme === 'light' ? '🌙' : '☀️';
    localStorage.setItem('theme', theme);
}

function toggleTheme() {
    applyTheme(document.body.classList.contains('light') ? 'dark' : 'light');
}

// ---------- Статус ----------
function setStatus(msg) {
    $('#status-line').textContent = msg;
    if (msg) $('#file-status').textContent = msg;
}

// ---------- Добавление папки в очередь ----------
async function addFolderToQueue() {
    try {
        const dir = await SelectDirectory();
        if (!dir) return;
        const files = await ListAudioInDir(dir);
        if (!files.length) { setStatus('В папке нет аудиофайлов'); return; }
        state.queue.push(...files.map(p => ({ path: p, status: 'pending' })));
        renderQueue();
        $('#queue-panel').classList.remove('hidden');
    } catch (e) { setStatus('' + e); }
}

function clearQueue() {
    state.queue = [];
    renderQueue();
    $('#queue-panel').classList.add('hidden');
}

// ---------- Привязка кнопок ----------
function bindButtons() {
    $('#btn-theme').addEventListener('click', toggleTheme);
    $('#btn-select').addEventListener('click', () => pickFile(false));
    $('#btn-select-multi').addEventListener('click', () => pickFile(true));
    $('#btn-start').addEventListener('click', startClicked);
    $('#btn-mic').addEventListener('click', toggleRecording);
    $('#btn-edit').addEventListener('click', toggleEdit);
    $('#btn-open-folder').addEventListener('click', openResultFolder);
    $('#btn-copy').addEventListener('click', copyResultText);
    $('#btn-dir').addEventListener('click', changeSaveDir);
    $('#play-btn').addEventListener('click', togglePlay);
    $('#btn-summarize').addEventListener('click', summarize);
    $('#btn-download').addEventListener('click', downloadSelectedModel);
    $('#download-select')?.addEventListener('change', updateDownloadButtonState);
    $('#model-select')?.addEventListener('change', (e) => {
        const val = e.target.value;
        const isInst = (state.installedModels || []).includes(val);
        $('#model-badge').textContent = val;
        if (!isInst) {
            const dl = $('#download-select');
            if (dl) {
                dl.value = val;
                updateDownloadButtonState();
            }
        }
    });
    $('#btn-add-folder').addEventListener('click', addFolderToQueue);
    $('#btn-clear-queue').addEventListener('click', clearQueue);
    $('#overlay-skip').addEventListener('click', skipOverlay);

    $('#set-save').addEventListener('click', saveSettings);
    $('#set-savedir-btn').addEventListener('click', changeSaveDir);
    $('#set-inbox-btn').addEventListener('click', changeInboxDir);
    $('#set-check-ollama')?.addEventListener('click', checkOllama);
    $('#set-reinstall').addEventListener('click', reinstallNow);
    $('#set-verify').addEventListener('click', verifyNow);
    $('#set-inbox-now').addEventListener('click', runInboxNow);

    $('#history-search').addEventListener('input', (e) => {
        renderHistory(e.target.value.trim());
    });

    $$('.htab').forEach(btn => {
        btn.addEventListener('click', () => {
            $$('.htab').forEach(b => b.classList.remove('active'));
            btn.classList.add('active');
            state.historyTab = btn.dataset.tab || 'all';
            const searchVal = $('#history-search')?.value.trim() || '';
            renderHistory(searchVal);
        });
    });

    $('#btn-open-transcode-dir')?.addEventListener('click', async () => {
        try {
            await OpenSaveDir();
        } catch (e) {
            setStatus('Не удалось открыть папку: ' + e);
        }
    });

    $('#btn-new-file')?.addEventListener('click', () => pickFile(false));
    $('#btn-res-new-file')?.addEventListener('click', () => pickFile(false));

    $('#btn-select-video')?.addEventListener('click', chooseVideo);
    $('#btn-clear-video')?.addEventListener('click', clearVideo);
    $('#btn-start-transcode')?.addEventListener('click', startTranscode);
    $('#btn-transcribe-converted')?.addEventListener('click', () => {
        if (state.lastConvertedAudio) {
            setSingleFile(state.lastConvertedAudio);
            setView('new');
            runTranscription(state.lastConvertedAudio);
        }
    });

    $$('.nav-item').forEach(b => {
        b.addEventListener('click', () => {
            if (b.dataset.view === 'new' && state.view === 'new' && state.currentFile) {
                pickFile(false);
                return;
            }
            setView(b.dataset.view);
        });
    });

    // drag & drop
    const dz = $('#dropzone');
    document.addEventListener('dragover', (e) => { e.preventDefault(); dz.classList.add('dragover'); });
    document.addEventListener('dragleave', (e) => { if (!e.relatedTarget) dz.classList.remove('dragover'); });
    document.addEventListener('drop', async (e) => {
        e.preventDefault();
        dz.classList.remove('dragover');
        const files = Array.from(e.dataTransfer.files).map(f => f.path).filter(Boolean);
        if (files.length) handleFiles(await HandleDroppedFiles(files));
    });
}

// ---------- Горячие клавиши ----------
function bindKeyboard() {
    document.addEventListener('keydown', (e) => {
        if (e.ctrlKey && e.key.toLowerCase() === 'o') {
            e.preventDefault();
            pickFile(false);
        }
        if (e.ctrlKey && e.key === 'Enter') {
            e.preventDefault();
            startClicked();
        }
        if (e.ctrlKey && e.key === 'ArrowUp') {
            e.preventDefault();
            setVolume(playerGet().volume + 0.05, true);
        }
        if (e.ctrlKey && e.key === 'ArrowDown') {
            e.preventDefault();
            setVolume(playerGet().volume - 0.05, true);
        }
    });
}
