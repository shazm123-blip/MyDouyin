import MyDouyinKit
import SwiftUI
#if os(macOS)
import AppKit
#endif

/// Unified playback `CommandMenu` shared by macOS and iPadOS/iOS hardware keyboards.
struct PlaybackCommands: Commands {
    let store: AppStore
    #if os(macOS)
    @FocusedValue(VideoPlaybackEngine.self) private var focusedPlayer
    #endif

    private var activePlayer: VideoPlaybackEngine? {
        #if os(macOS)
        return focusedPlayer
        #else
        return store.videoEngine
        #endif
    }

    private var target: MacPlaybackCommand.Target {
        guard let player = activePlayer else { return .inactive }
        #if os(macOS)
        if player !== store.videoEngine {
            guard let session = player.session else { return .inactive }
            return .auxiliary(live: session.isLive)
        }
        #endif
        if let active = store.activeVideoSession {
            #if os(macOS)
            guard let session = player.session, session.sessionId == active.sessionId else { return .inactive }
            #else
            let session = player.session ?? active
            #endif
            let position = session.episodes.firstIndex { $0.index == session.currentEpisodeIndex } ?? 0
            let effectiveCount = session.nextCard != nil ? max(session.episodes.count, position + 2) : session.episodes.count
            return .video(live: session.isLive, position: position, count: effectiveCount,
                          danmaku: session.danmaku.supported)
        }
        if store.audioEngine.isPlaying { return .audio }
        if store.ttsEngine.isSpeaking { return .narration }
        if store.audioEngine.hasActiveSession { return .audio }
        return .inactive
    }

    private var canMute: Bool {
        switch target {
        case .video, .auxiliary: true
        case .inactive, .audio, .narration: false
        }
    }

    var body: some Commands {
        CommandMenu("播放") {
            item(.toggle, "播放 / 暂停")
            item(.backward, "快退 \(store.preferences.seekStepSeconds) 秒")
            item(.forward, "快进 \(store.preferences.seekStepSeconds) 秒")
            item(.previous, "上一集")
            item(.next, "下一集")
            Divider()
            Button((activePlayer?.isMuted ?? false) ? "取消静音" : "静音") {
                guard let player = activePlayer, canMute else { return }
                guard !isTypingInMacTextInput else { return }
                player.toggleMute()
            }
            .keyboardShortcut("m", modifiers: [.shift, .command])
            .disabled(!canMute)

            Menu("倍速") {
                ForEach(PlaybackSpeed.video, id: \.self) { rate in
                    Button {
                        guard let player = activePlayer, canMute else { return }
                        player.setRate(rate)
                    } label: {
                        HStack {
                            Text(PlaybackSpeed.label(rate))
                            if let player = activePlayer, abs(player.playbackRate - rate) < 0.01 {
                                Image(systemName: "checkmark")
                            }
                        }
                    }
                }
            }
            .disabled(!canMute)

            item(.danmaku, store.preferences.danmaku.enabled ? "关闭弹幕" : "开启弹幕")
            item(.sidebar, "切换选集与分季侧栏")

            #if os(macOS)
            Divider()
            Button("进入 / 退出影院全屏") {
                NotificationCenter.default.post(name: .macToggleVideoFullscreen, object: nil)
            }
            .disabled(!canMute)

            Button("切换悬浮置顶小窗") {
                NotificationCenter.default.post(name: .macToggleVideoFloating, object: nil)
            }
            .keyboardShortcut("p", modifiers: [.option, .command])
            .disabled(!canMute)
            #endif

            Divider()
            Button("关闭当前播放器") {
                if store.activeVideoSession != nil {
                    Task { await store.closeVideoPlayer() }
                } else if store.activeReaderCard != nil {
                    store.activeReaderCard = nil
                }
            }
            .disabled(store.activeVideoSession == nil && store.activeReaderCard == nil)
        }
    }

    private var isTypingInMacTextInput: Bool {
        #if os(macOS)
        return NSApp.currentEvent?.type == .keyDown && NSApp.keyWindow?.firstResponder is NSText
        #else
        return false
        #endif
    }

    private func item(_ command: MacPlaybackCommand, _ label: String) -> some View {
        Button(label) {
            guard let player = activePlayer, command.enabled(for: target) else { return }
            guard !isTypingInMacTextInput else { return }
            switch command {
            case .toggle:
                switch target {
                case .video, .auxiliary: player.togglePlayPause()
                case .audio: store.audioEngine.togglePlayPause()
                case .narration: store.ttsEngine.togglePause()
                case .inactive: break
                }
            case .backward, .forward:
                let delta = Double(store.preferences.seekStepSeconds) * (command == .backward ? -1 : 1)
                if case .audio = target { store.audioEngine.skip(by: delta) }
                else { player.skip(by: delta) }
            case .previous, .next:
                Task { await store.stepVideoEpisode(delta: command == .previous ? -1 : 1) }
            case .danmaku: store.preferences.danmaku.enabled.toggle()
            case .sidebar: store.togglePlayerSidePane()
            }
        }
        .keyboardShortcut(command.shortcut)
        .disabled(!command.enabled(for: target))
    }
}
