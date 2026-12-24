use gpui_kit::Window;
use raw_window_handle::{HasWindowHandle, RawWindowHandle};
use windows_sys::Win32::{
    Foundation::*,
    System::Threading::CreateMutexW,
    UI::{Controls::Dialogs::*, WindowsAndMessaging::*},
};

pub const TITLE: &str = "我的音乐盒 · GPUI";

pub fn first_instance() -> bool {
    let name = windows_sys::w!("Local\\MyMusicGpuiInstance");
    unsafe {
        // 句柄保留到进程结束，Windows 会在退出时关闭它。
        let mutex = CreateMutexW(std::ptr::null(), 0, name);
        if mutex.is_null() || GetLastError() != ERROR_ALREADY_EXISTS {
            return true;
        }
        let title = TITLE.encode_utf16().chain([0]).collect::<Vec<_>>();
        let hwnd = FindWindowW(std::ptr::null(), title.as_ptr());
        if !hwnd.is_null() {
            if IsIconic(hwnd) != 0 {
                ShowWindowAsync(hwnd, SW_RESTORE);
            }
            SetForegroundWindow(hwnd);
        }
        false
    }
}

pub fn handle(window: &Window) -> isize {
    if let Ok(h) = HasWindowHandle::window_handle(window)
        && let RawWindowHandle::Win32(raw) = h.as_raw()
    {
        return raw.hwnd.get();
    }
    0
}

pub fn pin(window: &Window, pinned: bool) {
    unsafe {
        SetWindowPos(
            handle(window) as HWND,
            if pinned { HWND_TOPMOST } else { HWND_NOTOPMOST },
            0,
            0,
            0,
            0,
            SWP_NOMOVE | SWP_NOSIZE | SWP_NOACTIVATE,
        );
    }
}

pub fn color(owner: isize, rgba: u32) -> Option<u32> {
    let mut custom = [0xffffff; 16];
    let mut options = CHOOSECOLORW {
        lStructSize: std::mem::size_of::<CHOOSECOLORW>() as u32,
        hwndOwner: owner as HWND,
        rgbResult: rgba.swap_bytes() & 0xffffff,
        lpCustColors: custom.as_mut_ptr(),
        Flags: CC_FULLOPEN | CC_RGBINIT,
        ..Default::default()
    };
    (unsafe { ChooseColorW(&mut options) } != 0).then(|| options.rgbResult.swap_bytes() | 255)
}
