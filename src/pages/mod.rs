mod player;
mod playlist;
mod settings;

use crate::{
    app::{AppView, Picker, View},
    core::config::Mode,
    ui::*,
};
use gpui_kit::{assets::IconName as I, prelude::FluentBuilder as _, *};

impl AppView {
    fn key(&mut self, e: &KeyDownEvent, w: &mut Window, cx: &mut Context<Self>) {
        let key = e.keystroke.key.as_str();
        if key == "escape" {
            if self.menu {
                self.menu = false
            } else if self.list {
                self.list = false
            } else if self.view != View::Full {
                self.switch(View::Full, w)
            }
            self.focus.focus(w, cx);
        } else if self.list && self.search.focus_handle(cx).is_focused(w) {
            return;
        } else {
            match key {
                "space" if !e.is_held => self.toggle(cx),
                "left" => self.seek(self.state.position - 10., cx),
                "right" => self.seek(self.state.position + 10., cx),
                "m" if !e.is_held => self.adjust(None),
                _ => return,
            }
        }
        cx.stop_propagation();
        cx.notify()
    }
    fn transport(&self, cx: &Context<Self>) -> Div {
        let (name, tip) = if self.playing {
            (I::Pause, "暂停 · Space")
        } else {
            (I::Play, "播放 · Space")
        };
        row()
            .gap(px(if self.view == View::Mini { 1. } else { 6. }))
            .child(button(
                "prev",
                I::SkipBack,
                "上一首",
                |this, _, cx| this.advance(true, false, cx),
                cx,
            ))
            .child(button(
                "play",
                name,
                tip,
                |this, w, cx| {
                    this.focus.focus(w, cx);
                    if this.library.tracks.is_empty() {
                        this.pick(Picker::Folder, w, cx)
                    } else {
                        this.toggle(cx)
                    }
                },
                cx,
            ))
            .child(button(
                "next",
                I::SkipForward,
                "下一首",
                |this, _, cx| this.advance(false, false, cx),
                cx,
            ))
    }
    fn titlebar(&self, small: bool, w: &Window, cx: &Context<Self>) -> Div {
        let title = if self.library.tracks.is_empty() || small {
            self.title()
        } else {
            format!("我的音乐盒  -  {}", self.title())
        };
        row()
            .w_full()
            .h(px(36.))
            .flex_shrink_0()
            .bg(rgba(0x090d1680))
            .text_color(rgba(0xffffff99))
            .child(
                row()
                    .h_full()
                    .flex_1()
                    .min_w_0()
                    .pl_3()
                    .gap_2()
                    .window_control_area(WindowControlArea::Drag)
                    .child(img(self.icon.clone()).size(px(17.)).flex_shrink_0())
                    .child(
                        div()
                            .text_size(px(13.))
                            .truncate()
                            .text_color(rgba(self.state.theme.colors[5]))
                            .child(title),
                    ),
            )
            .child(
                button(
                    "menu",
                    I::Menu,
                    "设置",
                    |this, w, cx| {
                        this.focus.focus(w, cx);
                        this.menu = !this.menu;
                        this.confirm_clear = false
                    },
                    cx,
                )
                .when(self.menu, |d| d.bg(rgba(0xffffff22))),
            )
            .child(button(
                "min",
                I::Minus,
                "最小化",
                |_, w, _| w.minimize_window(),
                cx,
            ))
            .child(button(
                "max",
                if w.is_maximized() {
                    I::Minimize2
                } else {
                    I::Square
                },
                "最大化 / 还原",
                |_, w, _| w.zoom_window(),
                cx,
            ))
            .child(button(
                "close",
                I::X,
                "关闭",
                |this, w, _| {
                    this.save();
                    w.remove_window()
                },
                cx,
            ))
    }
    fn controls(&self, small: bool, cx: &Context<Self>) -> Div {
        let (mode, label) = match self.state.mode {
            Mode::Sequence => (I::ListOrdered, "顺序播放"),
            Mode::Repeat => (I::Repeat1, "单曲循环"),
            Mode::Shuffle => (I::Shuffle, "随机播放"),
        };
        let volume = if self.volume() == 0. {
            I::VolumeX
        } else {
            I::Volume2
        };
        let tools = row()
            .gap(px(1.))
            .child(
                button(
                    "mute",
                    volume,
                    "静音 / 恢复 · M",
                    |this, _, _| this.adjust(None),
                    cx,
                )
                .on_scroll(cx.listener(|this, e: &ScrollEvent, _, cx| {
                    this.adjust(Some(
                        this.volume() + f32::from(e.delta.pixel_delta(px(16.)).y).signum() * 0.05,
                    ));
                    cx.notify()
                })),
            )
            .child(
                self.bar(super::app::Drag::Volume, cx)
                    .w(px(if small { 40. } else { 58. }))
                    .mr_1(),
            )
            .child(button(
                "mode",
                mode,
                label,
                |this, _, _| {
                    this.state.mode = this.state.mode.next();
                    this.notify(match this.state.mode {
                        Mode::Sequence => "顺序播放",
                        Mode::Repeat => "单曲循环",
                        Mode::Shuffle => "随机播放",
                    })
                },
                cx,
            ))
            .child(
                button(
                    "playlist",
                    I::ListMusic,
                    "播放列表",
                    |this, w, cx| {
                        this.list = !this.list;
                        this.focus.focus(w, cx);
                        if this.list {
                            let cols = if w.viewport_size().width >= px(770.) {
                                2
                            } else {
                                1
                            };
                            let i = this
                                .filtered
                                .iter()
                                .position(|i| *i == this.index)
                                .unwrap_or(0);
                            this.scroll
                                .scroll_to_item_strict(i / cols, ScrollStrategy::Center);
                        }
                    },
                    cx,
                )
                .when(self.list, |d| d.text_color(rgb(0x86c5ff))),
            );
        let progress = row()
            .gap_3()
            .min_w_0()
            .child(self.bar(super::app::Drag::Time, cx).flex_1())
            .child(
                div()
                    .text_size(px(12.))
                    .text_color(rgba(0xffffff9c))
                    .child(format!(
                        "{} / {}",
                        time(self.preview.unwrap_or(self.state.position)),
                        if self.duration > 0. {
                            time(self.duration)
                        } else {
                            "--:--".into()
                        }
                    )),
            );
        let controls = div()
            .w_full()
            .flex_shrink_0()
            .text_color(rgba(self.state.theme.colors[1]));
        if small {
            controls
                .flex()
                .flex_col()
                .px_3()
                .pb_3()
                .gap_1()
                .child(progress.w_full())
                .child(
                    row()
                        .justify_between()
                        .child(self.transport(cx))
                        .child(tools),
                )
        } else {
            controls
                .flex()
                .items_center()
                .gap_4()
                .px_6()
                .h(px(88.))
                .pb_3()
                .child(self.transport(cx))
                .child(progress.flex_1())
                .child(tools)
        }
    }
    fn mini(&self, cx: &Context<Self>) -> Div {
        let line = self
            .lyrics
            .active(self.state.position)
            .map(|i| self.lyrics.lines[i].1.clone())
            .unwrap_or_else(|| self.title());
        col()
            .size_full()
            .px_3()
            .justify_center()
            .text_color(rgba(self.state.theme.colors[1]))
            .child(
                row()
                    .child(
                        row()
                            .flex_1()
                            .min_w_0()
                            .h(px(34.))
                            .gap_2()
                            .window_control_area(WindowControlArea::Drag)
                            .child(img(self.icon.clone()).size(px(16.)))
                            .child(
                                div()
                                    .text_size(px(12.))
                                    .truncate()
                                    .text_color(rgba(self.state.theme.colors[5]))
                                    .child(self.title()),
                            ),
                    )
                    .child(self.transport(cx))
                    .child(button(
                        "restore",
                        I::Maximize2,
                        "退出迷你模式",
                        |this, w, _| this.switch(View::Full, w),
                        cx,
                    )),
            )
            .child(
                div()
                    .h(px(38.))
                    .text_size(px(18.))
                    .font_weight(FontWeight::SEMIBOLD)
                    .text_color(rgba(self.state.theme.colors[3]))
                    .text_center()
                    .truncate()
                    .window_control_area(WindowControlArea::Drag)
                    .child(line),
            )
    }
}

impl Render for AppView {
    fn render(&mut self, w: &mut Window, cx: &mut Context<Self>) -> impl IntoElement {
        let size = w.viewport_size();
        let small = self.view == View::Small || size.width < px(740.);
        let mini = self.view == View::Mini || size.height < px(255.);
        let theme = &self.state.theme;
        let bg = theme
            .background
            .clone()
            .or_else(|| self.library.background.clone())
            .filter(|_| theme.enabled && !mini);
        if self.displayed_bg != bg {
            if let Some(old) = self.displayed_bg.take() {
                ImageSource::from(old).remove_asset(cx);
            }
            self.displayed_bg = bg.clone();
        }
        let mut root = col()
            .relative()
            .size_full()
            .overflow_hidden()
            .font_family("Microsoft YaHei UI")
            .text_size(px(14.))
            .text_color(rgb(0xf0f4ff))
            .bg(rgba(theme.colors[0]))
            .track_focus(&self.focus)
            .on_key_down(cx.listener(Self::key))
            .on_mouse_move(cx.listener(|this, e: &MouseMoveEvent, _, cx| {
                if this.drag.is_some() {
                    this.drag_to(e.position.x);
                    cx.notify()
                }
            }))
            .on_mouse_up(MouseButton::Left, cx.listener(Self::end_drag))
            .on_mouse_up_out(MouseButton::Left, cx.listener(Self::end_drag));
        if mini {
            root = root.child(self.mini(cx))
        } else {
            if let Some(bg) = bg {
                root = root.child(
                    img(bg)
                        .absolute()
                        .size_full()
                        .object_fit(ObjectFit::Cover)
                        .opacity(0.38),
                )
            }
            root = root.child(self.titlebar(small, w, cx));
            root = if self.list {
                root.child(self.playlist(w, cx))
            } else if self.library.tracks.is_empty() {
                root.child(self.welcome(w, cx))
            } else {
                root.child(self.player_page(small, w, cx))
            };
            root = root.child(self.controls(small, cx));
            if self.menu {
                root = root
                    .child(
                        div()
                            .absolute()
                            .inset_0()
                            .top(px(36.))
                            .occlude()
                            .on_mouse_down(
                                MouseButton::Left,
                                cx.listener(|this, _, _, cx| {
                                    this.menu = false;
                                    cx.notify()
                                }),
                            ),
                    )
                    .child(self.settings(w, cx));
            }
        }
        if let Some((message, _)) = &self.toast {
            root = root.child(
                center()
                    .absolute()
                    .w_full()
                    .bottom(px(if mini { 3. } else { 87. }))
                    .px_3()
                    .child(
                        div()
                            .rounded(px(9.))
                            .bg(rgb(0x233146))
                            .px_4()
                            .py_2()
                            .text_size(px(13.))
                            .child(message.clone()),
                    ),
            )
        }
        root
    }
}
