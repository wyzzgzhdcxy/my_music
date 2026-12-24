#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

mod app;
mod core;
mod pages;
mod services;
mod ui;

use crate::{
    app::AppView,
    core::{config::State, native},
};
use gpui_kit::*;

fn main() {
    if !native::first_instance() {
        return;
    }
    let mut state = State::load();
    if let Some(dir) = std::env::args_os()
        .nth(1)
        .map(std::path::PathBuf::from)
        .filter(|p| p.is_dir())
    {
        state.folder = Some(dir);
    }
    gpui_kit::application()
        .with_assets(assets::AllAssets)
        .run(move |cx| {
            gpui_kit::init(cx);
            component::Theme::change(component::ThemeMode::Dark, None, cx);
            let bounds = state
                .bounds
                .map(|[x, y, w, h]| {
                    Bounds::new(point(px(x), px(y)), size(px(w.max(320.)), px(h.max(300.))))
                })
                .filter(|b| cx.displays().iter().any(|d| d.bounds().contains(&b.origin)))
                .unwrap_or_else(|| Bounds::centered(None, size(px(924.), px(568.)), cx));
            let options = WindowOptions {
                titlebar: None,
                window_bounds: Some(WindowBounds::Windowed(bounds)),
                window_min_size: Some(size(px(300.), px(92.))),
                ..Default::default()
            };
            cx.on_window_closed(|cx, _| cx.quit()).detach();
            gpui_kit::open_window(options, cx, move |window, cx| {
                window.set_window_title(native::TITLE);
                cx.new(|cx| AppView::new(state, window, cx))
            })
            .detach_and_log_err(cx);
        });
}
