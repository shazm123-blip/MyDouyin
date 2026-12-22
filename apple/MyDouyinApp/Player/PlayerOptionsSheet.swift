import MyDouyinKit
import SwiftUI

/// Reusable quality choice list shared between HUD menus and `PlayerOptionsSheet`.
struct PlayerQualityChoices: View {
    @Environment(AppStore.self) private var store

    let session: CorePlaySession
    var onSelect: (() -> Void)? = nil
    var onSwitchStream: ((_ quality: String, _ audioTrack: String) async -> Void)? = nil

    var body: some View {
        ForEach(session.qualities) { q in
            Button {
                onSelect?()
                guard !q.active else { return }
                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                let activeAudio = session.audioTracks.first(where: \.active)?.id ?? ""
                Task {
                    if let onSwitchStream {
                        await onSwitchStream(q.id, activeAudio)
                    } else {
                        await store.playVideo(
                            card: session.asCard,
                            episodeIndex: session.currentEpisodeIndex,
                            episodeId: activeEp?.id ?? "",
                            routeId: activeRoute,
                            quality: q.id,
                            audioTrack: activeAudio,
                            replacingSessionID: session.sessionId
                        )
                    }
                }
            } label: {
                HStack {
                    Text(q.label)
                    Spacer()
                    if q.active { Image(systemName: "checkmark").foregroundStyle(Color.accentColor).accessibilityHidden(true) }
                }
            }
            .accessibilityAddTraits(q.active ? .isSelected : [])
        }
    }
}

/// Modal sheet for AirPlay, quality, audio tracks, subtitles, danmaku preferences, and sleep timer.
struct PlayerOptionsSheet: View {
    @Environment(AppStore.self) private var store

    let session: CorePlaySession
    let engine: VideoPlaybackEngine
    var onSwitchStream: ((_ quality: String, _ audioTrack: String) async -> Void)? = nil
    let onDismiss: () -> Void

    var body: some View {
        NavigationStack {
            Form {
                HStack {
                    Text("隔空播放")
                    Spacer()
                    AirPlayRouteButton().accessibilityLabel("隔空播放")
                }

                if !session.qualities.isEmpty {
                    Section("画质") {
                        PlayerQualityChoices(session: session, onSelect: onDismiss, onSwitchStream: onSwitchStream)
                    }
                }

                if session.audioTracks.count > 1 {
                    Section("多语言音轨") {
                        ForEach(session.audioTracks) { track in
                            Button {
                                onDismiss()
                                let activeEp = session.episodes.first { $0.index == session.currentEpisodeIndex }
                                let activeRoute = session.routes.first(where: \.active)?.id ?? ""
                                let activeQuality = session.qualities.first(where: \.active)?.id ?? ""
                                Task {
                                    if let onSwitchStream {
                                        await onSwitchStream(activeQuality, track.id)
                                    } else {
                                        await store.playVideo(
                                            card: session.asCard,
                                            episodeIndex: session.currentEpisodeIndex,
                                            episodeId: activeEp?.id ?? "",
                                            routeId: activeRoute,
                                            quality: activeQuality,
                                            audioTrack: track.id,
                                            replacingSessionID: session.sessionId
                                        )
                                    }
                                }
                            } label: {
                                HStack {
                                    Text(track.label)
                                    Spacer()
                                    if track.active { Image(systemName: "checkmark").foregroundStyle(Color.accentColor).accessibilityHidden(true) }
                                }
                            }
                            .accessibilityAddTraits(track.active ? .isSelected : [])
                        }
                    }
                }

                if !session.subtitles.isEmpty {
                    subtitleChoices
                }

                Section("弹幕设置") {
                    Toggle("显示弹幕", isOn: Binding(
                        get: { store.preferences.danmaku.enabled },
                        set: { store.preferences.danmaku.enabled = $0 }
                    ))
                    Picker("同屏区域", selection: Binding(
                        get: { store.preferences.danmaku.areaFraction },
                        set: { store.preferences.danmaku.areaFraction = $0 }
                    )) {
                        Text("上方 30%").tag(0.30)
                        Text("上方 35%").tag(0.35)
                        Text("上半屏 50%").tag(0.50)
                    }
                    Toggle("屏蔽顶部/底部弹幕", isOn: Binding(
                        get: { store.preferences.danmaku.blockTopBottom },
                        set: { store.preferences.danmaku.blockTopBottom = $0 }
                    ))
                    Toggle("屏蔽彩色弹幕", isOn: Binding(
                        get: { store.preferences.danmaku.blockColored },
                        set: { store.preferences.danmaku.blockColored = $0 }
                    ))
                }

                Section("定时关闭") {
                    Picker("睡眠定时", selection: Binding(
                        get: { engine.sleepTimerSelection },
                        set: { engine.setSleepTimer(minutes: $0) }
                    )) {
                        Text("关闭").tag(0)
                        Text("15 分钟").tag(15)
                        Text("30 分钟").tag(30)
                        Text("60 分钟").tag(60)
                        Text("播完本集停").tag(-1)
                    }
                    if let remaining = engine.sleepTimerRemainingSec, remaining > 0 {
                        LabeledContent("剩余时间", value: MediaFormatting.duration(remaining))
                    }
                }
            }
            .navigationTitle("播放与音画设置")
            #if os(iOS)
            .navigationBarTitleDisplayMode(.inline)
            #endif
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("完成", action: onDismiss)
                }
            }
        }
        .presentationDetents([.medium, .large])
        .presentationDragIndicator(.visible)
        #if os(macOS)
        .frame(minWidth: 380, minHeight: 420)
        #endif
    }

    private var subtitleChoices: some View {
        Section("字幕轨道") {
            Button {
                guard engine.session?.sessionId == session.sessionId else { return }
                engine.disableSubtitles()
            } label: {
                HStack {
                    Text("关闭字幕")
                    Spacer()
                    if engine.selectedSubtitleID.isEmpty { Image(systemName: "checkmark").accessibilityHidden(true) }
                }
            }
            .accessibilityAddTraits(engine.selectedSubtitleID.isEmpty ? .isSelected : [])
            ForEach(session.subtitles) { sub in
                Button {
                    guard engine.session?.sessionId == session.sessionId, let client = store.client else { return }
                    engine.requestSubtitle(sub, client: client)
                } label: {
                    HStack {
                        Text(sub.label)
                        Spacer()
                        if engine.pendingSubtitleID == sub.id {
                            ProgressView().controlSize(.small).accessibilityLabel("正在加载字幕")
                        }
                        if engine.selectedSubtitleID == sub.id {
                            Image(systemName: "checkmark").foregroundStyle(Color.accentColor).accessibilityHidden(true)
                        }
                    }
                }
                .accessibilityAddTraits(engine.selectedSubtitleID == sub.id ? .isSelected : [])
            }
            if let message = engine.subtitleErrorMessage {
                Label(message, systemImage: "exclamationmark.circle")
                    .font(.footnote)
                    .foregroundStyle(.secondary)
            }
        }
    }
}
