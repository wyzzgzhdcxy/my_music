fn main() {
    // 在构建时生成小图，原 Wails 资源保持原样。
    let src = "frontend/public/default_cover.jpeg";
    println!("cargo:rerun-if-changed={src}");
    let dest =
        std::path::PathBuf::from(std::env::var_os("OUT_DIR").unwrap()).join("default_cover.jpeg");
    let img = image::open(src).expect("无法读取默认封面");
    if img.width() > 512 {
        let small = img.resize(512, u32::MAX, image::imageops::FilterType::Lanczos3);
        let file = std::fs::File::create(dest).unwrap();
        image::codecs::jpeg::JpegEncoder::new_with_quality(std::io::BufWriter::new(file), 90)
            .encode_image(&small)
            .expect("无法编码默认封面");
    } else {
        std::fs::copy(src, dest).unwrap();
    }

    println!("cargo:rerun-if-changed=build/windows/icon.ico");
    println!("cargo:rerun-if-changed=assets/app.rc");
    #[cfg(windows)]
    embed_resource::compile("assets/app.rc", embed_resource::NONE)
        .manifest_required()
        .expect("无法嵌入应用图标");
}
