#if os(macOS)
import AppKit
import MyDouyinKit
import SwiftUI

struct MacPlaybackMenu: Commands {
    let store: AppStore
    @FocusedValue(VideoPlaybackEngine.self) private var player

    private var target: MacPlaybackCommand.Target {
        guard let player else { return .inactive }
        if player !== store.videoEngine {
            guard let session = player.session else { return .inactive }
            return .auxiliary(live: session.isLive)
        }
        if let active = store.activeVideoSession {
            guard let session = player.session, session.sessionId == active.sessionId else { return .inactive }
            let position = session.episodes.firstIndex { $0.index == session.currentEpisodeIndex } ?? 0
            let effectiveCount = session.nextCard != nil ? max(session.episodes.count, position + 2) : session.episodes.count
            return .video(live: session.isLive, position: position, count: effectiveCount,
                          danmaku: session.danmaku.supported)
        }
        if store.audioEngine.hasActiveSession { return .audio }
        if store.ttsEngine.isSpeaking { return .narration }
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
            Button((player?.isMuted ?? false) ? "取消静音" : "静音") {
                guard let player, canMute else { return }
                if NSApp.currentEvent?.type == .keyDown, NSApp.keyWindow?.firstResponder is NSText { return }
                player.toggleMute()
            }
            .keyboardShortcut("m", modifiers: [.option, .command])
            .disabled(!canMute)
            item(.danmaku, store.preferences.danmaku.enabled ? "关闭弹幕" : "开启弹幕")
            item(.sidebar, "切换选集与分季侧栏")
        }
    }

    private func item(_ command: MacPlaybackCommand, _ label: String) -> some View {
        Button(label) {
            guard let player, command.enabled(for: target) else { return }
            if NSApp.currentEvent?.type == .keyDown, NSApp.keyWindow?.firstResponder is NSText { return }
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
#endif
