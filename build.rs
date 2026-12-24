fn main() {
    println!("cargo:rerun-if-changed=build/windows/icon.ico");
    println!("cargo:rerun-if-changed=assets/app.rc");
    #[cfg(windows)]
    embed_resource::compile("assets/app.rc", embed_resource::NONE)
        .manifest_required()
        .expect("无法嵌入应用图标");
}
