// Bundle the UI here. The selected core only serves data.
#![cfg_attr(not(debug_assertions), windows_subsystem = "windows")]

use tauri::webview::{NewWindowResponse, WebviewWindowBuilder};
use tauri::{AppHandle, Manager, Url, WebviewUrl};
use tauri_plugin_opener::OpenerExt;

fn is_hub(url: &Url) -> bool {
    matches!(
        (url.scheme(), url.host_str(), url.port()),
        ("tauri", Some("localhost"), None) | ("http", Some("tauri.localhost"), None)
    )
}

/// A room id as the core makes them; anything else is never put into the page.
fn is_room(id: &str) -> bool {
    id.strip_prefix("room-")
        .is_some_and(|hex| !hex.is_empty() && hex.len() <= 32 && hex.bytes().all(|b| b.is_ascii_hexdigit()))
}

/// Shows one of the core's notifications under the app's name. Clicking it
/// brings the window forward and opens the room it is about.
#[tauri::command]
fn notify(app: AppHandle, title: String, subtitle: String, body: String, room: String, message: Option<u64>) -> Result<(), String> {
    #[cfg(target_os = "macos")]
    std::thread::spawn(move || {
        use mac_notification_sys::{Notification, NotificationResponse};
        let mut n = Notification::new();
        n.title(&title).message(&body).wait_for_click(true);
        if !subtitle.is_empty() {
            n.subtitle(&subtitle);
        }
        // Waits until it is clicked or dismissed.
        if !matches!(n.send(), Ok(NotificationResponse::Click)) {
            return;
        }
        let Some(w) = app.get_webview_window("main") else { return };
        let _ = w.unminimize();
        let _ = w.show();
        let _ = w.set_focus();
        if room == "system" || is_room(&room) {
            let message = message.unwrap_or_default();
            let _ = w.eval(&format!("window.agentHubOpenRoom && window.agentHubOpenRoom('{room}', {message})"));
        }
    });
    #[cfg(target_os = "macos")]
    return Ok(());
    #[cfg(not(target_os = "macos"))]
    {
        let _ = (app, title, subtitle, body, room, message);
        Err("notifications are shown only on macOS".into())
    }
}

fn main() {
    // Notifications come from the app itself, with its name and icon.
    #[cfg(target_os = "macos")]
    let _ = mac_notification_sys::set_application("local.agent-hub.desktop");
    tauri::Builder::default()
        .plugin(tauri_plugin_opener::init())
        .invoke_handler(tauri::generate_handler![notify])
        .setup(|app| {
            let handle = app.handle().clone();
            let opener = app.handle().clone();
            WebviewWindowBuilder::new(app, "main", WebviewUrl::App("index.html".into()))
                .title("agent-hub")
                .inner_size(1360.0, 900.0)
                .min_inner_size(860.0, 560.0)
                .title_bar_style(tauri::TitleBarStyle::Overlay)
                .hidden_title(true)
                // Tell agent-hub's page it runs in the app, so it leaves room
                // for the window controls over its sidebar.
                .initialization_script("document.documentElement.dataset.desktop = '1';")
                // Links leaving agent-hub open in the default browser.
                .on_navigation(move |url| {
                    if is_hub(url) {
                        return true;
                    }
                    if matches!(url.scheme(), "https" | "http" | "mailto") {
                        let _ = handle.opener().open_url(url.as_str(), None::<&str>);
                    }
                    false
                })
                .on_new_window(move |url, _| {
                    if !is_hub(&url) && matches!(url.scheme(), "https" | "http" | "mailto") {
                        let _ = opener.opener().open_url(url.as_str(), None::<&str>);
                    }
                    NewWindowResponse::Deny
                })
                .build()?;
            Ok(())
        })
        .run(tauri::generate_context!())
        .expect("error while running agent-hub desktop");
}
