fn main() {
    // App commands need a permission like any other: the page gets only those
    // its capability lists.
    tauri_build::try_build(
        tauri_build::Attributes::new()
            .app_manifest(tauri_build::AppManifest::new().commands(&["notify"])),
    )
    .expect("failed to run tauri-build");
}
