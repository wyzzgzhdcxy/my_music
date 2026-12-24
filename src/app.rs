use crate::{
    core::{
        config::{State, Theme, home},
        lyrics::Lyrics,
        native,
    },
    services::{
        audio::{self, Player},
        library::{self, Library},
        online::{self, Song},
    },
};
use gpui_kit::{
    component::input::{InputEvent, InputState},
    *,
};
use std::{
    fs,
    path::PathBuf,
    sync::Arc,
    time::{Duration, Instant},
};

#[derive(Clone, Copy, PartialEq, Default)]
pub enum View {
    #[default]
    Full,
    Small,
    Mini,
}
#[derive(Clone, Copy, PartialEq)]
pub enum Picker {
    Folder,
    Background,
    Export,
    Import,
}
#[derive(Clone, Copy)]
pub enum Drag {
    Time,
    Volume,
}

pub struct AppView {
    pub state: State,
    saved: State,
    last_save: Instant,
    pub library: Arc<Library>,
    pub index: usize,
    pub player: Option<Player>,
    pub playing: bool,
    pub loading: bool,
    pub duration: f32,
    pub lyrics: Lyrics,
    pub cover: Option<Arc<Image>>,
    pub displayed_bg: Option<PathBuf>,
    pub icon: Arc<Image>,
    pub fallback: Arc<Image>,
    pub view: View,
    pub menu: bool,
    pub list: bool,
    pub search: Entity<InputState>,
    pub results: Option<Vec<Song>>,
    pub searching: bool,
    pub filtered: Arc<Vec<usize>>,
    pub scroll: UniformListScrollHandle,
    pub focus: FocusHandle,
    pub toast: Option<(String, Instant)>,
    pub drag: Option<(Drag, Bounds<Pixels>)>,
    pub preview: Option<f32>,
    pub scanning: bool,
    pub confirm_clear: bool,
    // 工作线程只持有弱引用，切换目录或退出后停止读取上一轮标签。
    scan_token: Arc<()>,
    song_id: u64,
    load_id: u64,
    seek_id: u64,
    seeking: bool,
    request_id: u64,
    restore: Size<Pixels>,
}
impl AppView {
    pub fn new(state: State, window: &mut Window, cx: &mut Context<Self>) -> Self {
        let search = cx.new(|cx| InputState::new(window, cx).placeholder("搜索歌曲或歌手"));
        let focus = cx.focus_handle();
        focus.focus(window, cx);
        let mut app = Self {
            saved: state.clone(),
            state,
            last_save: Instant::now(),
            library: Default::default(),
            index: 0,
            player: None,
            playing: false,
            loading: false,
            duration: 0.,
            lyrics: Default::default(),
            cover: None,
            displayed_bg: None,
            icon: Arc::new(Image::from_bytes(
                ImageFormat::Png,
                include_bytes!("../frontend/public/icon.png").to_vec(),
            )),
            fallback: Arc::new(Image::from_bytes(
                ImageFormat::Jpeg,
                include_bytes!(concat!(env!("OUT_DIR"), "/default_cover.jpeg")).to_vec(),
            )),
            view: View::Full,
            menu: false,
            list: false,
            search,
            results: None,
            searching: false,
            filtered: Default::default(),
            scroll: Default::default(),
            focus,
            toast: None,
            drag: None,
            preview: None,
            scanning: false,
            confirm_clear: false,
            scan_token: Arc::new(()),
            song_id: 0,
            load_id: 0,
            seek_id: 0,
            seeking: false,
            request_id: 0,
            restore: window.viewport_size(),
        };
        if app.state.pinned {
            native::pin(window, true)
        }
        cx.subscribe(&app.search, |this, _, e, cx| {
            if matches!(e, InputEvent::Change) {
                this.filter(cx);
                this.scroll.scroll_to_item_strict(0, ScrollStrategy::Top);
                cx.notify()
            }
        })
        .detach();
        cx.observe_window_bounds(window, |this, window, _| {
            if this.view == View::Full && !window.is_maximized() {
                let b = window.bounds();
                if b.size.height >= px(300.) && b.origin.x > px(-20000.) {
                    this.state.bounds = Some([
                        b.origin.x.into(),
                        b.origin.y.into(),
                        b.size.width.into(),
                        b.size.height.into(),
                    ]);
                }
            }
        })
        .detach();
        cx.on_release(|this, _| this.save()).detach();
        cx.spawn(async move |weak, cx| {
            loop {
                let Ok(ms) = weak.update(cx, |this, cx| {
                    this.tick(cx);
                    if this.playing { 45 } else { 180 }
                }) else {
                    break;
                };
                cx.background_executor()
                    .timer(Duration::from_millis(ms))
                    .await;
            }
        })
        .detach();
        if let Some(folder) = app.state.folder.clone() {
            if let Some(path) = &app.state.track
                && let Some(lib) = Library::resume(&folder, path, app.state.duration)
            {
                app.library = Arc::new(lib);
                app.duration = app.state.duration;
                app.filter(cx);
                if app.state.resume_playback() {
                    app.toggle(cx);
                }
            } else {
                app.state.position = 0.;
                app.state.track = None;
            }
            app.scan(folder, cx)
        }
        app
    }

    pub fn notify(&mut self, msg: impl Into<String>) {
        self.toast = Some((msg.into(), Instant::now()));
    }
    pub fn save(&mut self) {
        self.last_save = Instant::now();
        self.state.duration = self.duration;
        self.state.was_playing = Some(self.playing);
        if self.state != self.saved {
            match self.state.save() {
                Ok(()) => self.saved = self.state.clone(),
                Err(e) => self.notify(format!("保存失败 · {e}")),
            }
        }
    }
    fn tick(&mut self, cx: &mut Context<Self>) {
        if self.last_save.elapsed().as_secs() >= 3 {
            self.save()
        }
        if self
            .toast
            .as_ref()
            .is_some_and(|(_, t)| t.elapsed().as_secs() >= 4)
        {
            self.toast = None;
            cx.notify()
        }
        if self.playing
            && !self.seeking
            && let Some(player) = &mut self.player
        {
            if player.sink.empty() {
                self.advance(false, true, cx);
            } else {
                self.state.position = player.sink.get_pos().as_secs_f32();
                if self.view == View::Full && !self.list {
                    player.spectrum()
                }
            }
            cx.notify()
        }
    }
    pub fn title(&self) -> String {
        self.library
            .tracks
            .get(self.index)
            .map(|t| t.name.clone())
            .unwrap_or_else(|| "我的音乐盒".into())
    }
    pub fn filter(&mut self, cx: &App) {
        self.request_id += 1;
        self.searching = false;
        self.results = None;
        self.filter_tracks(cx);
    }
    fn filter_tracks(&mut self, cx: &App) {
        let q = library::key(self.search.read(cx).value().as_ref());
        self.filtered = Arc::new(
            self.library
                .tracks
                .iter()
                .enumerate()
                .filter_map(|(i, t)| t.search.contains(&q).then_some(i))
                .collect(),
        );
    }
    fn background<R: Send + 'static>(
        &self,
        cx: &mut Context<Self>,
        work: impl FnOnce() -> R + Send + 'static,
        done: impl FnOnce(&mut Self, R, &mut Context<Self>) + 'static,
    ) {
        cx.spawn(async move |weak, cx| {
            let value = cx.background_executor().spawn(async move { work() }).await;
            let _ = weak.update(cx, move |this, cx| {
                done(this, value, cx);
                cx.notify()
            });
        })
        .detach();
    }

    pub fn scan(&mut self, folder: PathBuf, cx: &mut Context<Self>) {
        self.scan_token = Arc::new(());
        let token = Arc::downgrade(&self.scan_token);
        self.scanning = true;
        let current = self.state.track.clone();
        let path = folder.clone();
        self.background(
            cx,
            move || library::scan(&path, current.as_deref()),
            move |this, result, cx| {
                if token.upgrade().is_none() {
                    return;
                }
                this.scanning = false;
                let scan = match result {
                    Ok(scan) => scan,
                    Err(e) => {
                        if this.library.tracks.len() == 1 && this.library.tracks[0].pending {
                            this.stop();
                            this.library = Arc::default();
                            this.filter(cx);
                        }
                        this.notify(format!("{e:#}"));
                        return;
                    }
                };
                this.state.folder = Some(folder);
                this.library = scan.library.clone();
                let worker = token.clone();
                this.background(
                    cx,
                    move || scan.finish(|| worker.strong_count() > 0),
                    move |this, updated, cx| {
                        if token.upgrade().is_none() {
                            return;
                        }
                        if let Some(lib) = updated {
                            // 只替换同一次扫描的标签，保留用户在扫描途中进行的选曲、搜索和暂停。
                            let pending = this.library.tracks[this.index].pending;
                            this.library = lib;
                            this.filter_tracks(cx);
                            if pending {
                                if this.player.is_none() {
                                    this.duration = this.library.tracks[this.index].meta.seconds
                                }
                                this.load_details(cx);
                            }
                        }
                    },
                );
                let found = this
                    .library
                    .tracks
                    .iter()
                    .position(|t| Some(&t.path) == this.state.track.as_ref());
                this.filter(cx);
                if this.library.tracks.is_empty() {
                    this.stop();
                    this.state.track = None;
                    this.state.position = 0.;
                    this.duration = 0.;
                    this.index = 0;
                    this.lyrics = Lyrics::default();
                    this.clear_cover(cx);
                    this.notify("目录内没有支持的音频文件");
                    return;
                }
                if let Some(i) = found {
                    this.index = i;
                    if this.player.is_none() {
                        this.duration = this.library.tracks[i].meta.seconds
                    }
                    this.load_details(cx)
                } else {
                    this.select(0, false, cx)
                }
            },
        );
    }

    fn clear_cover(&mut self, cx: &mut App) {
        // img(Arc<Image>) 会把解码结果放进 GPUI 全局资源表。移除最后一个
        // 强引用后，窗口会在绘制下一帧时回收对应的纹理。
        if let Some(old) = self.cover.take() {
            old.remove_asset(cx);
        }
    }

    fn stop(&mut self) {
        self.song_id += 1;
        self.load_id += 1;
        self.seek_id += 1;
        self.seeking = false;
        self.playing = false;
        self.loading = false;
        self.player = None;
        self.preview = None;
        self.drag = None;
    }
    pub fn select(&mut self, index: usize, play: bool, cx: &mut Context<Self>) {
        if index >= self.library.tracks.len() {
            return;
        }
        self.stop();
        self.index = index;
        let t = &self.library.tracks[index];
        self.state.track = Some(t.path.clone());
        self.state.position = 0.;
        self.duration = t.meta.seconds;
        self.load_details(cx);
        if play {
            self.toggle(cx)
        }
    }
    pub fn load_details(&mut self, cx: &mut Context<Self>) {
        let Some(track) = self.library.tracks.get(self.index).cloned() else {
            return;
        };
        self.song_id += 1;
        self.clear_cover(cx);
        self.lyrics = Lyrics::default();
        let id = self.song_id;
        let t = track.clone();
        self.background(
            cx,
            move || library::details(&t),
            move |this, details, cx| {
                if this.song_id != id {
                    return;
                }
                this.lyrics = details.lyrics;
                this.cover = details.cover;
                let need_cover = this.cover.is_none();
                let need_text = this.lyrics.lines.is_empty();
                if !track.pending && (need_cover || need_text) && this.state.online_metadata {
                    this.background(
                        cx,
                        move || online::supplement(&track, need_cover, need_text),
                        move |this, extra, _| {
                            if this.song_id == id {
                                if need_cover {
                                    this.cover = extra.cover
                                }
                                if need_text {
                                    this.lyrics = extra.lyrics
                                }
                            }
                        },
                    );
                }
            },
        );
    }
    pub fn toggle(&mut self, cx: &mut Context<Self>) {
        if self.playing {
            self.playing = false;
            if let Some(p) = &self.player {
                p.sink.pause()
            }
            return;
        }
        let Some(path) = self
            .state
            .track
            .clone()
            .filter(|_| !self.library.tracks.is_empty())
        else {
            self.notify("请先选择音乐目录");
            return;
        };
        self.playing = true;
        if let Some(p) = &self.player {
            if !self.seeking {
                p.sink.play()
            }
            return;
        }
        if self.loading {
            return;
        }
        self.loading = true;
        self.load_id += 1;
        let id = self.load_id;
        self.background(
            cx,
            move || audio::decode(&path),
            move |this, result, cx| {
                if this.load_id != id {
                    return;
                }
                this.loading = false;
                match result.and_then(|src| Player::open(src, this.volume())) {
                    Ok(p) => {
                        if p.duration > 0. {
                            this.duration = p.duration
                        }
                        this.player = Some(p);
                        if this.state.position > 0. && this.duration > 0. {
                            this.seek(this.state.position, cx)
                        } else if this.playing {
                            this.player.as_ref().unwrap().sink.play()
                        }
                    }
                    Err(e) => {
                        this.playing = false;
                        this.notify(format!("播放失败 · {e:#}"))
                    }
                }
            },
        );
    }
    pub fn advance(&mut self, back: bool, ended: bool, cx: &mut Context<Self>) {
        if self.scanning && self.library.tracks.len() == 1 && self.library.tracks[0].pending {
            // 正在恢复的单首曲目只是占位，等真实列表就绪后再处理播放结束。
            return;
        }
        let i = self
            .state
            .mode
            .advance(self.index, self.library.tracks.len(), back, ended);
        self.select(i, true, cx)
    }
    pub fn seek(&mut self, pos: f32, cx: &mut Context<Self>) {
        if self.duration <= 0. {
            return;
        }
        let pos = pos.clamp(0., (self.duration - 0.05).max(0.));
        self.state.position = pos;
        let Some(sink) = self.player.as_ref().map(|p| p.sink.clone()) else {
            return;
        };
        self.seek_id += 1;
        let id = self.seek_id;
        self.seeking = true;
        self.background(
            cx,
            move || sink.try_seek(Duration::from_secs_f32(pos)),
            move |this, result, _| {
                if id != this.seek_id {
                    return;
                }
                this.seeking = false;
                if let Some(p) = &this.player {
                    if this.playing {
                        p.sink.play()
                    }
                    if result.is_err() {
                        this.state.position = p.sink.get_pos().as_secs_f32();
                        this.notify("此音频不支持跳转")
                    }
                }
            },
        );
    }
    pub fn volume(&self) -> f32 {
        if self.state.muted {
            0.
        } else {
            self.state.volume
        }
    }
    pub fn adjust(&mut self, volume: Option<f32>) {
        if let Some(value) = volume {
            self.state.volume = value.clamp(0., 1.);
            self.state.muted = false;
        } else if self.state.volume == 0. {
            self.state.volume = 1.;
            self.state.muted = false
        } else {
            self.state.muted = !self.state.muted
        }
        if let Some(p) = &self.player {
            p.sink.set_volume(self.volume())
        }
    }
    pub fn lookup(&mut self, cx: &mut Context<Self>) {
        if self.results.is_some() {
            self.filter(cx);
            return;
        }
        let term = self.search.read(cx).value().to_string();
        if self.searching {
            return;
        }
        self.searching = true;
        self.request_id += 1;
        let id = self.request_id;
        self.background(
            cx,
            move || online::search(&term),
            move |this, result, _| {
                if this.request_id != id {
                    return;
                }
                this.searching = false;
                match result {
                    Ok(songs) => {
                        this.results = Some(songs);
                        this.scroll.scroll_to_item_strict(0, ScrollStrategy::Top)
                    }
                    Err(e) => this.notify(format!("搜索失败 · {e}")),
                }
            },
        );
    }

    pub fn switch(&mut self, view: View, window: &mut Window) {
        if self.view == View::Full
            && window.viewport_size().height >= px(255.)
            && !window.is_maximized()
        {
            self.restore = window.viewport_size()
        }
        self.menu = false;
        self.list = false;
        if window.is_maximized() {
            window.zoom_window()
        }
        self.view = view;
        window.resize(match view {
            View::Full => self.restore,
            View::Small => size(px(340.), px(490.)),
            View::Mini => size(px(390.), px(100.)),
        });
        native::pin(window, self.state.pinned || view == View::Mini);
    }

    pub fn pick(&mut self, pick: Picker, window: &mut Window, cx: &mut Context<Self>) {
        self.menu = false;
        let dialog = rfd::AsyncFileDialog::new().set_parent(window);
        cx.spawn(async move |weak, cx| {
            let file = match pick {
                Picker::Folder => dialog.set_title("选择音乐目录").pick_folder().await,
                Picker::Background => {
                    dialog
                        .add_filter("背景图片", &["jpg", "jpeg", "png", "gif", "bmp", "webp"])
                        .pick_file()
                        .await
                }
                Picker::Import => dialog.add_filter("主题", &["json"]).pick_file().await,
                Picker::Export => dialog.set_title("选择主题导出位置").pick_folder().await,
            };
            let Some(file) = file else { return };
            let path = file.path().to_owned();
            let _ = weak.update(cx, move |this, cx| {
                match pick {
                    Picker::Folder => this.scan(path, cx),
                    Picker::Background => {
                        this.state.theme.background = Some(path);
                        this.state.theme.enabled = true;
                    }
                    Picker::Import => match Theme::import(&path) {
                        Ok(t) => this.state.theme = t,
                        Err(e) => this.notify(format!("加载主题失败 · {e}")),
                    },
                    Picker::Export => {
                        let theme = this.state.theme.clone();
                        this.background(
                            cx,
                            move || theme.export(&path),
                            |this, result, _| match result {
                                Ok(()) => this.notify("已导出到「我的音乐盒主题」"),
                                Err(e) => this.notify(format!("导出失败 · {e}")),
                            },
                        );
                    }
                }
                cx.notify()
            });
        })
        .detach();
    }
    pub fn color(&mut self, i: usize, window: &Window, cx: &mut Context<Self>) {
        let owner = native::handle(window);
        let current = self.state.theme.colors[i];
        self.background(
            cx,
            move || native::color(owner, current),
            move |this, result, _| {
                if let Some(color) = result {
                    this.state.theme.colors[i] = color
                }
            },
        );
    }

    pub fn clear(&mut self, cx: &mut Context<Self>) {
        if !self.confirm_clear {
            self.confirm_clear = true;
            return;
        }
        self.confirm_clear = false;
        self.menu = false;
        self.state.online_metadata = false;
        self.clear_cover(cx);
        self.song_id += 1;
        self.background(
            cx,
            move || -> std::io::Result<()> {
                for (folder, ext) in [("cover", "jpg"), ("lyrics", "lrc")] {
                    let dir = home().join(folder);
                    if !dir.is_dir() {
                        continue;
                    }
                    for entry in fs::read_dir(dir)? {
                        let path = entry?.path();
                        if path.is_file() && path.extension().is_some_and(|e| e == ext) {
                            fs::remove_file(path)?
                        }
                    }
                }
                Ok(())
            },
            |this, result, cx| {
                match result {
                    Ok(()) => this.notify("已清空 GPUI 缓存，联网匹配已关闭"),
                    Err(e) => this.notify(format!("清理失败 · {e}")),
                }
                if let Some(dir) = this.state.folder.clone() {
                    this.scan(dir, cx)
                }
            },
        )
    }
}
