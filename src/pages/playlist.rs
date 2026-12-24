use crate::{
    app::{AppView, Picker},
    ui::*,
};
use gpui_kit::{assets::IconName as I, component::input::Input, prelude::FluentBuilder as _, *};

fn badge(label: &'static str, gold: bool) -> Div {
    div()
        .flex_shrink_0()
        .rounded(px(4.))
        .px(px(5.))
        .py(px(1.))
        .text_size(px(11.))
        .bg(rgba(if gold { 0xf5ae3c22 } else { 0x6db5ff22 }))
        .text_color(rgb(if gold { 0xffbc67 } else { 0x88c5ff }))
        .child(label)
}

impl AppView {
    pub fn playlist(&self, w: &Window, cx: &Context<Self>) -> Div {
        let width = w.viewport_size().width;
        let small = width < px(600.);
        let cols = if width >= px(770.) && self.results.is_none() {
            2
        } else {
            1
        };
        let count = self.results.as_ref().map_or(self.filtered.len(), Vec::len);
        let heading = if self.results.is_some() {
            "网络搜索"
        } else {
            "播放列表"
        };
        let title = div()
            .text_size(px(16.))
            .flex_1()
            .truncate()
            .font_weight(FontWeight::BOLD)
            .child(format!("{heading} ({count})"));
        let header = row()
            .w_full()
            .gap_2()
            .px_3()
            .py_2()
            .border_b_1()
            .border_color(rgba(0xffffff16))
            .when(!small, |d| d.child(title))
            .child(
                div()
                    .when(small, |d| d.flex_1().min_w_0())
                    .when(!small, |d| d.w(px(226.)))
                    .child(Input::new(&self.search).cleanable(true)),
            )
            .child(button(
                "folder",
                I::FolderOpen,
                "选择音乐目录",
                |this, w, cx| this.pick(Picker::Folder, w, cx),
                cx,
            ))
            .child(button(
                "refresh",
                I::RefreshCw,
                "刷新",
                |this, w, cx| {
                    if let Some(dir) = this.state.folder.clone() {
                        this.scan(dir, cx)
                    } else {
                        this.pick(Picker::Folder, w, cx)
                    }
                },
                cx,
            ))
            .child(
                row()
                    .id("network")
                    .px_2()
                    .h(px(30.))
                    .gap_1()
                    .rounded(px(6.))
                    .cursor_pointer()
                    .bg(rgb(0x203954))
                    .text_color(rgb(0xb6d9ff))
                    .hover(|d| d.bg(rgb(0x284767)))
                    .on_click(cx.listener(|this, _, _, cx| {
                        this.lookup(cx);
                        cx.notify()
                    }))
                    .child(icon(
                        if self.results.is_some() {
                            I::ArrowLeft
                        } else {
                            I::Search
                        },
                        14.,
                    ))
                    .when(!small, |d| {
                        d.child(if self.results.is_some() {
                            "返回本地"
                        } else {
                            "搜网络"
                        })
                    }),
            );
        let mut page = col().flex_1().min_h_0().bg(rgba(0x0d1321ed)).child(header);
        if count == 0 || self.scanning || self.searching {
            return page.child(center().flex_1().text_color(rgb(0x8294ac)).child(
                if self.scanning {
                    "正在扫描音乐目录…"
                } else if self.searching {
                    "正在搜索…"
                } else if self.library.tracks.is_empty() && self.results.is_none() {
                    "选择音乐目录后，歌曲会出现在这里"
                } else {
                    "没有匹配的歌曲"
                },
            ));
        }
        page = page.child(
            uniform_list(
                "tracks",
                count.div_ceil(cols),
                cx.processor(move |this, range: std::ops::Range<usize>, _, cx| {
                    range
                        .map(|row_index| {
                            let mut line = row().w_full().h(px(43.)).gap_2().px_3();
                            for i in row_index * cols..(row_index + 1) * cols {
                                if let Some(results) = &this.results {
                                    if let Some(song) = results.get(i) {
                                        let id = song.id;
                                        line = line.child(
                                            row()
                                                .id(("web", i))
                                                .flex_1()
                                                .gap_3()
                                                .h(px(36.))
                                                .px_2()
                                                .rounded(px(7.))
                                                .cursor_pointer()
                                                .hover(|d| d.bg(rgba(0xffffff10)))
                                                .on_click(move |_, _, cx| {
                                                    cx.open_url(&format!(
                                                        "https://music.163.com/#/song?id={id}"
                                                    ))
                                                })
                                                .child(div().flex_1().truncate().child(format!(
                                                    "{}  ·  {}",
                                                    song.name,
                                                    song.artists()
                                                )))
                                                .when(!small, |d| {
                                                    d.child(
                                                        div()
                                                            .flex_1()
                                                            .truncate()
                                                            .text_color(rgb(0x91a2b9))
                                                            .child(song.album.name.clone()),
                                                    )
                                                })
                                                .child(time(song.duration as f32 / 1000.))
                                                .child(icon(I::ExternalLink, 14.)),
                                        );
                                    }
                                    continue;
                                }
                                let Some(&idx) = this.filtered.get(i) else {
                                    line = line.child(div().flex_1());
                                    continue;
                                };
                                let t = &this.library.tracks[idx];
                                let current = idx == this.index;
                                line = line.child(
                                    row()
                                        .id(("track", idx))
                                        .flex_1()
                                        .min_w_0()
                                        .gap(px(6.))
                                        .rounded(px(7.))
                                        .h(px(35.))
                                        .px_2()
                                        .cursor_pointer()
                                        .when(current, |d| d.bg(rgb(0x1c334d)))
                                        .hover(|d| d.bg(rgb(0x233953)))
                                        .on_click(cx.listener(move |this, _, w, cx| {
                                            this.focus.focus(w, cx);
                                            this.select(idx, true, cx);
                                            this.list = false;
                                            cx.notify()
                                        }))
                                        .child(div().truncate().child(t.name.clone()))
                                        .when(!small, |d| {
                                            d.child(
                                                div()
                                                    .flex_shrink_0()
                                                    .text_size(px(11.))
                                                    .text_color(rgb(0x7c899e))
                                                    .child(t.size.clone()),
                                            )
                                        })
                                        .child(badge(t.quality, t.quality == "无损"))
                                        .when(
                                            t.lyric.is_some()
                                                || t.meta.lyrics
                                                || current && !this.lyrics.lines.is_empty(),
                                            |d| {
                                                d.child(badge(
                                                    if t.lyric.is_none() && t.meta.lyrics {
                                                        "嵌"
                                                    } else {
                                                        "词"
                                                    },
                                                    false,
                                                ))
                                            },
                                        )
                                        .when(
                                            t.cover.is_some()
                                                || t.meta.picture
                                                || current && this.cover.is_some(),
                                            |d| d.child(badge("图", true)),
                                        )
                                        .when(current, |d| {
                                            d.child(div().flex_1()).child(
                                                div()
                                                    .text_color(rgb(0x8ecbff))
                                                    .child(icon(I::AudioLines, 16.)),
                                            )
                                        }),
                                );
                            }
                            line
                        })
                        .collect::<Vec<_>>()
                }),
            )
            .track_scroll(&self.scroll)
            .flex_1()
            .w_full(),
        );
        page
    }
}
