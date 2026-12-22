import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

@main
struct MyDouyinAppleApp: App {
    #if os(macOS)
    @NSApplicationDelegateAdaptor(MacAppLifecycleDelegate.self) private var appDelegate
    #elseif os(iOS)
    @UIApplicationDelegateAdaptor(IOSAppOrientationDelegate.self) private var orientationDelegate
    #endif
    @State private var store = AppStore()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        #if os(macOS)
        Window("MyMedia", id: "main") {
            MacShellView()
                .frame(minWidth: 960, minHeight: 620)
                .focusedSceneValue(store.videoEngine)
                .environment(store)
                .onGeometryChange(for: CGSize.self) { $0.size } action: { store.updateCatalogSize($0) }
                .onAppear { appDelegate.store = store }
                .task {
                    appDelegate.store = store
                    await store.bootstrap()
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
                .onReceive(NotificationCenter.default.publisher(for: NSApplication.didHideNotification)) { _ in
                    store.handleEnterBackground()
                }
                .onReceive(NotificationCenter.default.publisher(for: NSApplication.didUnhideNotification)) { _ in
                    store.handleEnterForeground()
                }
        }
        .defaultSize(width: 1180, height: 760)
        .commands {
            CommandGroup(after: .newItem) {
                Button("立即同步 WebDAV") {
                    Task { await store.syncWebDAVNow(upload: false) }
                }
                .keyboardShortcut("s", modifiers: [.command, .option, .shift])

                Button("刷新离线缓存与历史") {
                    Task {
                        await store.refreshHistory()
                        await store.refreshDownloads()
                    }
                }
                .keyboardShortcut("r", modifiers: [.command, .shift])

                Button("刷新当前页面") {
                    NotificationCenter.default.post(name: .macRefreshActiveView, object: nil)
                }
                .keyboardShortcut("r", modifiers: [.command])
            }

            AppNavigationCommands(store: store)
            PlaybackCommands(store: store)
        }
        .onChange(of: scenePhase) { _, phase in
            handleScenePhase(phase)
        }

        // Auxiliary independent video window for macOS multitasking
        WindowGroup("视频窗口", id: "video-window", for: CoreMediaCard.self) { $card in
            if let card {
                MacAuxiliaryPlayerWindow(card: card)
                    .frame(minWidth: 560, minHeight: 360)
                    .environment(store)
            }
        }
        .defaultSize(width: 860, height: 520)

        // Native macOS Settings window (⌘,)
        Settings {
            NativeSettingsView()
                .storeToastHost(bottomInset: 12)
                .environment(store)
        }
        .windowResizability(.contentSize)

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
            MacMenuBarAudioLabel(audioEngine: store.audioEngine, ttsEngine: store.ttsEngine)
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
            AppNavigationCommands(store: store)
            PlaybackCommands(store: store)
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

/// Isolated navigation command menu so keyboard-shortcut tracking does not invalidate
/// top-level App / Scene bodies on unrelated store mutations.
private struct AppNavigationCommands: Commands {
    let store: AppStore

    var body: some Commands {
        CommandMenu("前往") {
            let overlayActive = store.activeVideoSession != nil || store.activeReaderCard != nil
            Button("全局搜索") {
                store.requestDestination(.search)
            }
            .keyboardShortcut("f", modifiers: [.command])
            .disabled(overlayActive)

            Divider()

            Button("首页") {
                store.requestDestination(.home)
            }
            .keyboardShortcut("1", modifiers: [.command])
            .disabled(overlayActive)

            Button(AppleMode.bili.displayName) {
                store.requestDestination(.mode(.bili))
            }
            .keyboardShortcut("2", modifiers: [.command])
            .disabled(overlayActive)

            Button(AppleMode.youtube.displayName) {
                store.requestDestination(.mode(.youtube))
            }
            .keyboardShortcut("3", modifiers: [.command])
            .disabled(overlayActive)

            Button(AppleMode.hongguo.displayName) {
                store.requestDestination(.mode(.hongguo))
            }
            .keyboardShortcut("4", modifiers: [.command])
            .disabled(overlayActive)

            Button(AppleMode.fanqie.displayName) {
                store.requestDestination(.mode(.fanqie))
            }
            .keyboardShortcut("5", modifiers: [.command])
            .disabled(overlayActive)

            Button(AppleMode.ximalaya.displayName) {
                store.requestDestination(.mode(.ximalaya))
            }
            .keyboardShortcut("6", modifiers: [.command])
            .disabled(overlayActive)

            Divider()

            Button("离线缓存") {
                store.requestDestination(.downloads)
            }
            .keyboardShortcut("7", modifiers: [.command])
            .disabled(overlayActive)
        }
    }
}

#if os(macOS)
private struct MacMenuBarAudioLabel: View {
    let audioEngine: AudioPlaybackEngine
    let ttsEngine: DualEngineTTS

    var body: some View {
        Label(
            "MyMedia 听书播控",
            systemImage: (audioEngine.isPlaying || ttsEngine.isSpeaking) ? "waveform" : "headphones"
        )
    }
}

/// Bounded macOS termination hook giving `store.shutdown()` up to 2 seconds to flush
/// progress, preferences, feed positions, and WebDAV before process exit.
@MainActor
final class MacAppLifecycleDelegate: NSObject, NSApplicationDelegate {
    weak var store: AppStore?
    private var isTerminating = false
    private var hasReplied = false

    func applicationShouldTerminate(_ sender: NSApplication) -> NSApplication.TerminateReply {
        guard let store, !isTerminating else { return .terminateNow }
        isTerminating = true
        hasReplied = false

        let shutdownTask = Task { @MainActor [weak self] in
            await store.shutdown()
            self?.completeTermination(sender)
        }
        Task { @MainActor [weak self] in
            try? await Task.sleep(for: .seconds(2))
            shutdownTask.cancel()
            self?.completeTermination(sender)
        }
        return .terminateLater
    }

    private func completeTermination(_ sender: NSApplication) {
        guard !hasReplied else { return }
        hasReplied = true
        sender.reply(toApplicationShouldTerminate: true)
    }
}
#endif

#if os(iOS)
@MainActor
enum AppOrientationController {
    /// Respect natural system rotation on all screens rather than locking non-video phone views to portrait.
    static var supportedMask: UIInterfaceOrientationMask = .all

    static func setLandscapeFullscreen(_ landscape: Bool, isPortraitVideo: Bool) {
        let target: UIInterfaceOrientationMask = isPortraitVideo
            ? .portrait
            : (landscape ? .landscapeRight : .portrait)
        apply(mask: .all, forceOrientation: target)
    }

    static func resetToDefault() {
        apply(mask: .all, forceOrientation: nil)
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
