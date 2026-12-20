import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

@main
struct MyDouyinAppleApp: App {
    #if os(iOS)
    @UIApplicationDelegateAdaptor(IOSAppOrientationDelegate.self) private var orientationDelegate
    #endif
    @State private var store = AppStore()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        #if os(macOS)
        Window("MyMedia", id: "main") {
            MacShellView()
                .environment(store)
                .onGeometryChange(for: CGSize.self) { $0.size } action: { store.updateCatalogSize($0) }
                .task { await store.bootstrap() }
                .onOpenURL { url in
                    Task { await store.handleDeepLink(url) }
                }
                .onReceive(NotificationCenter.default.publisher(for: NSApplication.willTerminateNotification)) { _ in
                    Task { await store.shutdown() }
                }
                .onContinueUserActivity(HandoffPayload.Kind.watch.rawValue) { act in
                    Task { await store.handleHandoff(act) }
                }
                .onContinueUserActivity(HandoffPayload.Kind.read.rawValue) { act in
                    Task { await store.handleHandoff(act) }
                }
                .onContinueUserActivity(HandoffPayload.Kind.listen.rawValue) { act in
                    Task { await store.handleHandoff(act) }
                }
        }
        .defaultSize(width: 1180, height: 760)
        .commands {
            CommandGroup(after: .newItem) {
                Button("立即同步 WebDAV") {
                    Task { await store.syncWebDAVNow(upload: false) }
                }
                .keyboardShortcut("s", modifiers: [.command, .shift])
            }

            CommandMenu("播放") {
                Button("播放 / 暂停") {
                    if store.activeVideoSession != nil {
                        store.videoEngine.togglePlayPause()
                    } else if store.audioEngine.hasActiveSession {
                        store.audioEngine.togglePlayPause()
                    } else if store.ttsEngine.isSpeaking {
                        store.ttsEngine.togglePause()
                    }
                }
                .keyboardShortcut("p", modifiers: [.command])

                Button("快退 \(store.preferences.seekStepSeconds) 秒") {
                    if store.activeVideoSession != nil {
                        store.videoEngine.skip(by: -Double(store.preferences.seekStepSeconds))
                    } else if store.audioEngine.hasActiveSession {
                        store.audioEngine.skip(by: -Double(store.preferences.seekStepSeconds))
                    }
                }
                .keyboardShortcut(.leftArrow, modifiers: [.command])

                Button("快进 \(store.preferences.seekStepSeconds) 秒") {
                    if store.activeVideoSession != nil {
                        store.videoEngine.skip(by: Double(store.preferences.seekStepSeconds))
                    } else if store.audioEngine.hasActiveSession {
                        store.audioEngine.skip(by: Double(store.preferences.seekStepSeconds))
                    }
                }
                .keyboardShortcut(.rightArrow, modifiers: [.command])

                Button("上一集") {
                    Task { await store.stepVideoEpisode(delta: -1) }
                }
                .keyboardShortcut("[", modifiers: [.command])

                Button("下一集") {
                    Task { await store.stepVideoEpisode(delta: 1) }
                }
                .keyboardShortcut("]", modifiers: [.command])

                Divider()

                Button(store.preferences.danmaku.enabled ? "关闭弹幕" : "开启弹幕") {
                    store.preferences.danmaku.enabled.toggle()
                }
                .keyboardShortcut("d", modifiers: [.command])

                Button("切换选集与分季侧栏") {
                    store.togglePlayerSidePane()
                }
                .keyboardShortcut("b", modifiers: [.command, .shift])
            }
        }
        .onChange(of: scenePhase) { _, phase in
            handleScenePhase(phase)
        }

        // Auxiliary independent video window for macOS multitasking
        WindowGroup("视频窗口", id: "video-window", for: CoreMediaCard.self) { $card in
            if let card {
                MacAuxiliaryPlayerWindow(card: card)
                    .environment(store)
            }
        }
        .defaultSize(width: 860, height: 520)

        // Native macOS Settings window (⌘,)
        Settings {
            NativeSettingsView()
                .environment(store)
        }

        // Persistent macOS Menu Bar Extra for Ximalaya & Fanqie TTS audio controls
        MenuBarExtra(
            isInserted: Binding(
                get: {
                    switch store.preferences.menuBarVisibility {
                    case .always: true
                    case .hidden: false
                    case .whenPlaying: store.audioEngine.hasActiveSession || store.ttsEngine.isSpeaking
                    }
                },
                set: { _ in }
            )
        ) {
            MenuBarAudioPopover {
                NSApp.activate(ignoringOtherApps: true)
            }
            .environment(store)
        } label: {
            Label(
                "MyMedia 听书播控",
                systemImage: (store.audioEngine.isPlaying || store.ttsEngine.isSpeaking) ? "waveform" : "headphones"
            )
        }
        .menuBarExtraStyle(.window)
        #else
        WindowGroup("MyMedia") {
            IPadShellView()
                .environment(store)
                .onGeometryChange(for: CGSize.self) { $0.size } action: { store.updateCatalogSize($0) }
                .task { await store.bootstrap() }
                .onReceive(NotificationCenter.default.publisher(for: UIApplication.willTerminateNotification)) { _ in
                    Task { await store.shutdown() }
                }
                .onOpenURL { url in
                    Task { await store.handleDeepLink(url) }
                }
                .onContinueUserActivity(HandoffPayload.Kind.watch.rawValue) { act in
                    Task { await store.handleHandoff(act) }
                }
                .onContinueUserActivity(HandoffPayload.Kind.read.rawValue) { act in
                    Task { await store.handleHandoff(act) }
                }
                .onContinueUserActivity(HandoffPayload.Kind.listen.rawValue) { act in
                    Task { await store.handleHandoff(act) }
                }
        }
        .commands {
            CommandMenu("播放") {
                Button("播放 / 暂停") {
                    if store.activeVideoSession != nil {
                        store.videoEngine.togglePlayPause()
                    } else if store.audioEngine.hasActiveSession {
                        store.audioEngine.togglePlayPause()
                    }
                }
                .keyboardShortcut("p", modifiers: [.command, .option])

                Button("快退 \(store.preferences.seekStepSeconds) 秒") {
                    store.videoEngine.skip(by: -Double(store.preferences.seekStepSeconds))
                }
                .keyboardShortcut(.leftArrow, modifiers: [.command])

                Button("快进 \(store.preferences.seekStepSeconds) 秒") {
                    store.videoEngine.skip(by: Double(store.preferences.seekStepSeconds))
                }
                .keyboardShortcut(.rightArrow, modifiers: [.command])

                Button("上一集") {
                    Task { await store.stepVideoEpisode(delta: -1) }
                }
                .keyboardShortcut("[", modifiers: [.command])

                Button("下一集") {
                    Task { await store.stepVideoEpisode(delta: 1) }
                }
                .keyboardShortcut("]", modifiers: [.command])

                Divider()

                Button(store.preferences.danmaku.enabled ? "关闭弹幕" : "开启弹幕") {
                    store.preferences.danmaku.enabled.toggle()
                }
                .keyboardShortcut("d", modifiers: [.command])

                Button("切换选集与分季侧栏") {
                    store.togglePlayerSidePane()
                }
                .keyboardShortcut("b", modifiers: [.command, .shift])
            }
        }
        .onChange(of: scenePhase) { _, phase in
            handleScenePhase(phase)
        }
        #endif
    }

    private func handleScenePhase(_ phase: ScenePhase) {
        switch phase {
        case .background:
            store.handleEnterBackground()
        case .active:
            store.handleEnterForeground()
        default:
            break
        }
    }
}

#if os(iOS)
@MainActor
enum AppOrientationController {
    private static var isPhone: Bool {
        UIDevice.current.userInterfaceIdiom == .phone
    }

    static var supportedMask: UIInterfaceOrientationMask = UIDevice.current.userInterfaceIdiom == .phone
        ? .portrait
        : .all

    static func updateForVideo(isPortraitVideo: Bool) {
        let allowLandscape = VideoPlaybackEngine.allowsLandscapeRotation(
            isPortraitVideo: isPortraitVideo,
            isPhone: isPhone
        )
        let targetMask: UIInterfaceOrientationMask = isPhone
            ? (allowLandscape ? .allButUpsideDown : .portrait)
            : .all
        apply(mask: targetMask, forceOrientation: allowLandscape ? nil : (isPhone ? .portrait : nil))
    }

    static func setLandscapeFullscreen(_ landscape: Bool, isPortraitVideo: Bool) {
        guard isPhone else { return }
        if isPortraitVideo {
            apply(mask: .portrait, forceOrientation: .portrait)
            return
        }
        apply(
            mask: .allButUpsideDown,
            forceOrientation: landscape ? .landscapeRight : .portrait
        )
    }

    static func resetToDefault() {
        let defaultMask: UIInterfaceOrientationMask = isPhone ? .portrait : .all
        apply(mask: defaultMask, forceOrientation: isPhone ? .portrait : nil)
    }

    private static func apply(
        mask: UIInterfaceOrientationMask,
        forceOrientation: UIInterfaceOrientationMask?
    ) {
        let maskChanged = supportedMask != mask
        supportedMask = mask

        let windowScenes = UIApplication.shared.connectedScenes
            .compactMap { $0 as? UIWindowScene }

        for scene in windowScenes {
            for window in scene.windows {
                notifySupportedOrientationsRecursive(from: window.rootViewController)
            }
            if let forceOrientation {
                let needsForce: Bool
                if forceOrientation == .portrait {
                    needsForce = scene.interfaceOrientation.isLandscape || maskChanged
                } else {
                    needsForce = !scene.interfaceOrientation.isLandscape
                }
                if needsForce {
                    scene.requestGeometryUpdate(.iOS(interfaceOrientations: forceOrientation)) { _ in }
                }
            }
        }
    }

    private static func notifySupportedOrientationsRecursive(from vc: UIViewController?) {
        guard let vc else { return }
        vc.setNeedsUpdateOfSupportedInterfaceOrientations()
        for child in vc.children {
            notifySupportedOrientationsRecursive(from: child)
        }
        if let presented = vc.presentedViewController {
            notifySupportedOrientationsRecursive(from: presented)
        }
    }
}

final class IOSAppOrientationDelegate: NSObject, UIApplicationDelegate {
    func application(
        _ application: UIApplication,
        supportedInterfaceOrientationsFor window: UIWindow?
    ) -> UIInterfaceOrientationMask {
        AppOrientationController.supportedMask
    }
}
#endif
