const $ = (selector) => document.querySelector(selector);
const all = (selector) => [...document.querySelectorAll(selector)];
const repo = 'https://github.com/FlameMida/agent-hud';
const locales = ['en', 'zh-CN', 'zh-TW', 'ja', 'ko'];
const copy = {
  en: {
    lang: 'EN',
    copied: 'Copied!',
    manual: 'Select and copy the command',
    shell: 'Run in your terminal.',
    codex: 'Run both commands in your terminal. Requires Codex CLI v0.174 or later.',
    full: 'Three rows of session details',
    compact: 'Two rows of essentials',
    minimal: 'One row with quota and cost',
    zen: 'Model and context only',
    title: 'One statusline for your coding agents',
  },
  'zh-CN': {
    lang: '简中',
    skip: '跳到演示',
    demo: '在线演示',
    features: '功能模块',
    install: '安装',
    notes: '更新日志',
    hero1: '不同的助手，',
    hero2: '同一套状态栏。',
    lead: '查看上下文用量、配额、费用和 Git 分支。配置一次，切换 AI 编程助手时沿用熟悉的终端布局。',
    start: '开始安装',
    works: '已支持',
    extend: '申请适配新助手',
    demoTitle: '试试哪种布局更顺手。',
    sample: '示例数据',
    ctx: '上下文用量',
    full: '三行展示会话详情',
    compact: '两行保留常用信息',
    minimal: '单行显示配额和费用',
    zen: '专注模型和上下文',
    modTitle: '18 个模块，按需组合。',
    modDesc: '选择你关心的指标，按行排列、左右对齐。在配置工作室里，同时预览宽屏和窄屏效果。',
    m1: '查看上下文和 Token 用量',
    m2: '跟踪配额与会话费用',
    m3: '掌握分支、工具和任务进度',
    read: '阅读项目文档',
    installTitle: '装进你的终端。',
    installDesc: '单个 Go 二进制文件，全程本地运行。刷新状态栏不发起网络请求，也不消耗额外 Token。',
    download: '下载二进制文件',
    claude: '在 Claude Code 会话中运行。',
    shell: '在终端里运行。',
    codex: '在终端依次运行两条命令。需要 Codex CLI v0.174 或更高版本。',
    copy: '复制',
    copied: '已复制',
    manual: '请选中命令复制',
    guide: '安装指南',
    issues: '反馈问题',
    downloadVideo: '下载宣传片',
    title: '不同的编程助手，同一套终端状态栏',
  },
  'zh-TW': {
    lang: '繁中',
    skip: '跳到示範',
    demo: '線上示範',
    features: '功能模組',
    install: '安裝',
    notes: '更新紀錄',
    hero1: '不同的助手，',
    hero2: '同一套狀態列。',
    lead: '在終端機裡查看上下文用量、配額、費用及 Git 分支。只需設定一次，切換 AI 程式設計助手時仍可沿用熟悉的版面。',
    start: '開始安裝',
    works: '已支援',
    extend: '建議支援新助手',
    demoTitle: '試試哪種版面最順手。',
    sample: '範例資料',
    ctx: '上下文用量',
    full: '三列顯示工作階段詳情',
    compact: '兩列保留常用資訊',
    minimal: '單列顯示配額與費用',
    zen: '專注於模型與上下文',
    modTitle: '18 個模組，按需組合。',
    modDesc: '選取你關心的指標，編排位置與對齊方式。設定工作室能同時預覽寬版和窄版效果。',
    m1: '查看上下文和 Token 用量',
    m2: '追蹤配額和工作階段費用',
    m3: '掌握分支、工具和任務進度',
    read: '閱讀專案文件',
    installTitle: '安裝到終端機。',
    installDesc: '單一 Go 執行檔，在本機運作。重新整理狀態列無需網路請求，也不會額外耗用 Token。',
    download: '下載執行檔',
    claude: '在 Claude Code 工作階段執行。',
    shell: '在終端機執行。',
    codex: '在終端機依序執行這兩個指令。需要 Codex CLI v0.174 以上版本。',
    copy: '複製',
    copied: '已複製',
    manual: '請選取指令複製',
    guide: '安裝指南',
    issues: '問題回報',
    downloadVideo: '下載宣傳短片',
    title: '不同的程式設計助手，同一套終端機狀態列',
  },
  ja: {
    lang: '日本語',
    skip: 'デモへ',
    demo: 'デモ',
    features: 'モジュール',
    install: 'インストール',
    notes: 'リリースノート',
    hero1: 'エージェントを変えても、',
    hero2: '同じステータスライン。',
    lead: 'コンテキスト使用量、利用枠、コスト、Git ブランチをターミナルで確認。設定は一度だけ。どのコーディングエージェントでも使い慣れた表示を保てます。',
    start: '導入する',
    works: '対応ツール',
    extend: '対応リクエスト',
    demoTitle: '好みのレイアウトを試す',
    sample: 'サンプルデータ',
    ctx: 'コンテキスト使用量',
    full: '3 行で詳細を表示',
    compact: '必要な情報を 2 行に',
    minimal: '利用枠と料金を 1 行で表示',
    zen: 'モデルとコンテキストに集中',
    modTitle: '18 のモジュールを自由に配置。',
    modDesc:
      '表示する指標を選び、行や左右の配置を調整。設定スタジオなら幅の異なる画面を同時にプレビューできます。',
    m1: 'コンテキストとトークン使用量',
    m2: '利用枠とセッション料金',
    m3: 'ブランチ、ツール、タスクの進捗',
    read: 'ドキュメントを読む',
    installTitle: 'ターミナルで始める',
    installDesc: '単一の Go バイナリでローカル動作。表示更新のための通信や追加のトークン消費はありません。',
    download: 'バイナリをダウンロード',
    claude: 'Claude Code のセッションで実行します。',
    shell: 'ターミナルで実行します。',
    codex: 'ターミナルで順に実行します。Codex CLI v0.174 以降が必要です。',
    copy: 'コピー',
    copied: 'コピーしました',
    manual: 'コマンドを選択してコピーしてください',
    guide: '導入ガイド',
    issues: '問題を報告',
    downloadVideo: '動画をダウンロード',
    title: 'コーディングエージェントに共通のステータスライン',
  },
  ko: {
    lang: '한국어',
    skip: '데모로 이동',
    demo: '라이브 데모',
    features: '모듈',
    install: '설치',
    notes: '릴리스 노트',
    hero1: '에이전트가 바뀌어도',
    hero2: '상태 표시줄은 그대로.',
    lead: '터미널에서 컨텍스트 사용량, 할당량, 비용, Git 브랜치를 확인하세요. 한 번 설정하면 코딩 에이전트를 바꿔도 익숙한 레이아웃을 유지합니다.',
    start: '시작하기',
    works: '지원 도구',
    extend: '지원 요청',
    demoTitle: '원하는 레이아웃을 찾아보세요.',
    sample: '예시 데이터',
    ctx: '컨텍스트 사용량',
    full: '세 줄로 세션 정보 표시',
    compact: '두 줄에 핵심 정보 표시',
    minimal: '한 줄에 할당량과 비용 표시',
    zen: '모델과 컨텍스트에 집중',
    modTitle: '18개 모듈을 자유롭게 배치하세요.',
    modDesc:
      '필요한 지표만 선택하고 행과 정렬을 설정하세요. 설정 스튜디오에서 좁은 화면과 넓은 화면을 동시에 확인할 수 있습니다.',
    m1: '컨텍스트 및 토큰 사용량 확인',
    m2: '할당량 및 세션 비용 추적',
    m3: '브랜치, 도구 및 작업 진행 상황 확인',
    read: '문서 읽기',
    installTitle: '터미널에서 시작하세요.',
    installDesc:
      '단일 Go 바이너리가 로컬에서 실행됩니다. 상태 표시줄을 새로 고칠 때 네트워크 요청이나 추가 토큰이 필요하지 않습니다.',
    download: '바이너리 다운로드',
    claude: 'Claude Code 세션에서 실행하세요.',
    shell: '터미널에서 실행하세요.',
    codex: '터미널에서 두 명령을 순서대로 실행하세요. Codex CLI v0.174 이상이 필요합니다.',
    copy: '복사',
    copied: '복사 완료',
    manual: '명령을 선택하고 복사하세요',
    guide: '설치 가이드',
    issues: '문제 신고',
    downloadVideo: '영상 다운로드',
    title: '코딩 에이전트를 위한 통합 상태 표시줄',
  },
};
const commands = {
  claude: '/plugin install agent-hud --marketplace FlameMida/agent-hud',
  codex:
    'codex plugin marketplace add https://github.com/FlameMida/agent-hud\ncodex plugin add agent-hud@agent-hud',
  agy: 'agy plugin install https://github.com/FlameMida/agent-hud',
  pi: 'pi install npm:agent-hud',
};
const base = Object.fromEntries(all('[data-i]').map((el) => [el.dataset.i, el.textContent]));
const requested = new URLSearchParams(location.search).get('lang');
const browser = navigator.language.toLowerCase();
const initial = browser.startsWith('zh')
  ? /hant|tw|hk|mo/.test(browser)
    ? 'zh-TW'
    : 'zh-CN'
  : browser.split('-')[0];
let locale = locales.includes(requested) ? requested : locales.includes(initial) ? initial : 'en';
let currentAgent = 'claude',
  preset = 'full',
  copyTimer;
const film = $('#film'),
  video = $('video');
const text = (key) => copy[locale][key] || base[key] || copy.en[key];

function selectAgent(agent) {
  currentAgent = agent;
  const sections = {
    claude: '1-claude-code',
    agy: '2-antigravity-cli-agy',
    pi: '3-pi-coding-agent',
    codex: '4-codex-cli-v0174',
  };
  $('[data-doc="install"]').hash = sections[agent];
  all('[data-agent]').forEach((el) => el.setAttribute('aria-pressed', String(el.dataset.agent === agent)));
  $('#cmd').textContent = commands[agent];
  $('#how').textContent = text(['agy', 'pi'].includes(agent) ? 'shell' : agent);
  $('#copied').textContent = '';
}
function choosePreset(value) {
  preset = value;
  all('[data-preset]').forEach((el) => el.setAttribute('aria-pressed', String(el.dataset.preset === value)));
  $('#preset').textContent = value;
  $('#hud').dataset.layout = value;
  $('#presetNote').textContent = text(value);
}
function meter(node, pct) {
  if (!node.firstElementChild) for (let i = 0; i < 12; i++) node.append(document.createElement('i'));
  Array.from(node.children).forEach((el, i) => el.classList.toggle('on', i < Math.round(pct * 0.12)));
}
function updateContext() {
  const n = Number($('#context').value);
  $('#usage').textContent = $('#percentage').textContent = n + '%';
  $('#context').setAttribute('aria-valuetext', n + '%');
  const color = n >= 90 ? '#ffa29e' : n >= 70 ? '#ffc391' : '#92f4cd';
  $('#usage').style.color = $('#context-bar').style.color = color;
  meter($('#context-bar'), n);
}
function applyLanguage() {
  document.documentElement.lang = locale;
  document.title = 'agent-hud — ' + text('title');
  $('#language').value = locale;
  $('#lang-name').textContent = text('lang');
  all('[data-i]').forEach((el) => (el.textContent = text(el.dataset.i)));

  const docs = repo + '/blob/main/README' + (locale === 'en' ? '' : '.' + locale) + '.md';
  for (const el of all('[data-doc]')) el.href = el.dataset.doc === 'contribute' ? repo + '/issues/new' : docs;
  const suffix = locale === 'zh-CN' ? '-zh' : '';
  const source = 'media/agent-hud' + suffix + '.mp4';
  setFilm(source);
  choosePreset(preset);
  selectAgent(currentAgent);
}

$('#language').addEventListener('change', (e) => {
  locale = e.target.value;
  const url = new URL(location.href);
  url.searchParams.set('lang', locale);
  history.replaceState(null, '', url);
  applyLanguage();
});
for (const node of all('[data-agent]')) node.addEventListener('click', () => selectAgent(node.dataset.agent));
for (const node of all('[data-to]')) node.addEventListener('click', () => selectAgent(node.dataset.to));
for (const node of all('[data-preset]'))
  node.addEventListener('click', () => choosePreset(node.dataset.preset));
for (const node of all('[data-percent]')) meter(node, Number(node.dataset.percent));
$('#context').addEventListener('input', updateContext);
$('#copy').addEventListener('click', async () => {
  clearTimeout(copyTimer);
  try {
    await navigator.clipboard.writeText(commands[currentAgent]);
    $('#copied').textContent = text('copied');
  } catch {
    const range = document.createRange();
    range.selectNodeContents($('#cmd'));
    const s = getSelection();
    s.removeAllRanges();
    s.addRange(range);
    $('#copied').textContent = text('manual');
  }
  copyTimer = setTimeout(() => ($('#copied').textContent = ''), 2800);
});
const mediaLabels = {
  en: [
    'Play film',
    'Pause',
    'Mute',
    'Unmute',
    'Volume',
    'Subtitles',
    'Off',
    'Full screen',
    'Exit full screen',
    'Seek',
  ],
  'zh-CN': [
    '播放宣传片',
    '暂停',
    '静音',
    '取消静音',
    '音量',
    '字幕',
    '关闭字幕',
    '全屏',
    '退出全屏',
    '播放进度',
  ],
  'zh-TW': [
    '播放宣傳短片',
    '暫停',
    '靜音',
    '取消靜音',
    '音量',
    '字幕',
    '關閉字幕',
    '全螢幕',
    '結束全螢幕',
    '播放進度',
  ],
  ja: [
    '動画を再生',
    '一時停止',
    'ミュート',
    'ミュート解除',
    '音量',
    '字幕',
    'オフ',
    '全画面',
    '全画面を終了',
    '再生位置',
  ],
  ko: [
    '영상 재생',
    '일시 정지',
    '음소거',
    '음소거 해제',
    '음량',
    '자막',
    '끄기',
    '전체 화면',
    '전체 화면 종료',
    '재생 위치',
  ],
};
const playButton = $('#toggle-play'),
  screenButton = $('#toggle-screen'),
  slider = $('#scrub'),
  sound = $('#sound'),
  volume = $('#volume'),
  cc = $('#captions'),
  fullscreen = $('#fullscreen');
function describe(node, s) {
  node.title = s;
  node.setAttribute('aria-label', s);
}
function buttonIcon(button, glyph) {
  button.querySelector('use').setAttribute('href', '#' + glyph);
}
function captions(lang) {
  for (const track of video.textTracks) track.mode = track.language === lang ? 'showing' : 'disabled';
  cc.value = lang;
  cc.parentElement.classList.toggle('selected', Boolean(lang));
}
function refreshControls() {
  const [play, pause, mute, unmute, loudness, subtitles, off, expand, restore, seek] = mediaLabels[locale];
  const quiet = video.muted || video.volume === 0;
  const expanded = document.fullscreenElement === film || film.classList.contains('maximized');
  describe(video, play + ' · agent-hud');
  describe(playButton, video.paused ? play : pause);
  describe(screenButton, video.paused ? play : pause);
  describe(sound, quiet ? unmute : mute);
  describe(volume, loudness);
  describe(cc, subtitles);
  describe(slider, seek);
  describe(fullscreen, expanded ? restore : expand);
  cc.options[0].textContent = off;
  buttonIcon(playButton, video.paused ? 'play' : 'pause');
  buttonIcon(sound, quiet ? 'quiet' : 'loud');
  buttonIcon(fullscreen, expanded ? 'shrink' : 'expand');
  volume.value = quiet ? 0 : video.volume;
  volume.style.setProperty('--amount', volume.value * 100 + '%');
}
function setFilm(source) {
  $('.movie-link').href = source;
  if (video.getAttribute('src') !== source) {
    const position = video.currentTime,
      playing = !video.paused;
    video.src = source;
    if (position > 0) video.currentTime = position;
    if (playing) video.play().catch(refreshControls);
  }
  captions(['en', 'zh-CN'].includes(locale) ? '' : locale);
  refreshControls();
}
function refreshTime() {
  const duration = Number.isFinite(video.duration) ? video.duration : 30;
  const seconds = Math.floor(video.currentTime);
  slider.max = duration;
  slider.value = video.currentTime;
  slider.style.setProperty('--amount', (100 * video.currentTime) / duration + '%');
  $('#position').textContent = Math.floor(seconds / 60) + ':' + String(seconds % 60).padStart(2, '0');
  slider.setAttribute('aria-valuetext', $('#position').textContent + ' / 0:30');
}
function toggle() {
  if (!video.paused) {
    video.pause();
    return;
  }
  if (video.ended) video.currentTime = 0;
  video.play().catch(() => {
    if (video.error) nativePlayer();
  });
}
function nativePlayer() {
  video.controls = true;
  screenButton.hidden = true;
  $('#transport').hidden = true;
}
playButton.addEventListener('click', toggle);
screenButton.addEventListener('click', toggle);
video.addEventListener('error', nativePlayer);
for (const event of ['pause', 'play', 'ended', 'volumechange'])
  video.addEventListener(event, refreshControls);
for (const event of ['loadedmetadata', 'timeupdate', 'seeked', 'emptied'])
  video.addEventListener(event, refreshTime);
slider.addEventListener('input', () => {
  video.currentTime = Number(slider.value);
  refreshTime();
});
sound.addEventListener('click', () => {
  if (video.volume === 0) {
    video.volume = 1;
    video.muted = false;
  } else video.muted = !video.muted;
});
volume.addEventListener('input', () => {
  video.volume = Number(volume.value);
  video.muted = video.volume === 0;
});
cc.addEventListener('change', () => captions(cc.value));
document.addEventListener('fullscreenchange', refreshControls);
function maximize(active) {
  film.classList.toggle('maximized', active);
  document.documentElement.classList.toggle('watching', active);
  refreshControls();
}
fullscreen.addEventListener('click', async () => {
  if (film.classList.contains('maximized')) return maximize(false);
  if (document.fullscreenElement === film) return document.exitFullscreen();
  try {
    if (document.fullscreenEnabled && film.requestFullscreen) {
      await film.requestFullscreen();
      return;
    }
    if (video.webkitEnterFullscreen) {
      video.webkitEnterFullscreen();
      return;
    }
  } catch {
    // Some embedded browsers deny fullscreen even when the API is exposed.
  }
  maximize(true);
});
document.addEventListener('keydown', (e) => {
  if (e.key === 'Escape' && film.classList.contains('maximized')) {
    maximize(false);
    fullscreen.focus({ preventScroll: true });
  }
});
applyLanguage();
updateContext();
if (!video.error && video.canPlayType('video/mp4')) {
  video.controls = false;
  screenButton.hidden = false;
  $('#transport').hidden = false;
}
