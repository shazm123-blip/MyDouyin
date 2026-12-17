import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#elseif canImport(UIKit)
import UIKit
#endif

@main
struct MyDouyinAppleApp: App {
    @State private var store = AppStore()
    @Environment(\.scenePhase) private var scenePhase

    var body: some Scene {
        #if os(macOS)
        WindowGroup("MyDouyin") {
            MacShellView()
                .environment(store)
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
                "MyDouyin 听书播控",
                systemImage: (store.audioEngine.isPlaying || store.ttsEngine.isSpeaking) ? "waveform" : "headphones"
            )
        }
        .menuBarExtraStyle(.window)
        #else
        WindowGroup("MyDouyin") {
            IPadShellView()
                .environment(store)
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
