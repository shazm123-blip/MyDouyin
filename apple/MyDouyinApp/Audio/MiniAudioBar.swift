import MyDouyinKit
import SwiftUI

#if os(iOS)
@available(iOS 26.0, *)
struct AudioTabAccessory: View {
    @Environment(\.tabViewBottomAccessoryPlacement) private var placement
    let onExpand: () -> Void

    var body: some View {
        MiniAudioBar(isInlineAccessory: true, isCompact: placement == .inline, onExpand: onExpand)
    }
}
#endif

/// Cross-mode floating mini audio bar (for Ximalaya audiobooks & Fanqie TTS).
public struct MiniAudioBar: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme

    public var isInlineAccessory: Bool = false
    @Environment(\.dynamicTypeSize) private var typeSize
    private let isCompact: Bool
    public let onExpand: () -> Void

    public init(isInlineAccessory: Bool = false, isCompact: Bool = false, onExpand: @escaping () -> Void) {
        self.isInlineAccessory = isInlineAccessory
        self.isCompact = isCompact
        self.onExpand = onExpand
    }

    private var preferTTS: Bool {
        store.ttsEngine.isSpeaking && !store.audioEngine.isPlaying
    }

    private var ttsDisplayTitle: String {
        if let title = store.activeTTSChapter?.bookTitle, !title.isEmpty { return title }
        if !store.activeTTSBookTitle.isEmpty { return store.activeTTSBookTitle }
        if let title = store.activeReaderCard?.title, !title.isEmpty { return title }
        return "番茄听书"
    }

    private var ttsDisplaySubtitle: String {
        let chapterTitle = store.activeTTSChapter?.title ?? ""
        let engineLabel = store.ttsEngine.activeEngineLabel
        if !chapterTitle.isEmpty {
            return "\(chapterTitle) · \(engineLabel)"
        }
        return engineLabel
    }

    public var body: some View {
        if !preferTTS, let session = store.audioEngine.session {
            let title = session.subtitle.isEmpty ? session.title : session.subtitle
            let row = HStack(spacing: isCompact ? 4 : 12) {
                Button(action: onExpand) {
                    HStack(spacing: 10) {
                        if !isCompact && !typeSize.isAccessibilitySize {
                            AsyncCoverImage(url: session.cover, source: session.source, mediaID: session.id, maxPixels: 140)
                                .frame(width: 36, height: 36)
                                .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                        }
                        VStack(alignment: .leading, spacing: 2) {
                            Text(title)
                                .font(.subheadline.weight(.semibold))
                                .lineLimit(1)
                            if !isCompact && !typeSize.isAccessibilitySize && title != session.title {
                                Text(session.title)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                        }
                    }
                    .frame(minWidth: 44, maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(title == session.title ? title : "\(title)，\(session.title)")
                .accessibilityHint("展开播放器")

                Button {
                    store.audioEngine.togglePlayPause()
                } label: {
                    Image(systemName: store.audioEngine.isPlaying ? "pause.fill" : "play.fill")
                        .font(.title3)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(store.audioEngine.isPlaying ? "暂停播放" : "继续播放")

                Button {
                    store.closeAudioPlayer()
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("停止并关闭迷你播放器")
            }
            .padding(.horizontal, isCompact ? 4 : 14)
            .padding(.vertical, isInlineAccessory ? 0 : 6)

            if isInlineAccessory {
                row
            } else {
                row
                    .adaptiveChrome(.regularMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Color.appHairline, lineWidth: 0.5))
                    .shadow(color: .black.opacity(0.12), radius: 10, y: 4)
                    .padding(.horizontal, 14)
                    .padding(.bottom, 8)
            }
        } else if store.ttsEngine.isSpeaking {
            let bookTitle = ttsDisplayTitle
            let subtitle = ttsDisplaySubtitle
            let row = HStack(spacing: isCompact ? 4 : 12) {
                Button {
                    store.openActiveTTSReader()
                } label: {
                    HStack(spacing: 10) {
                        if !isCompact && !typeSize.isAccessibilitySize {
                            let fanqieAccent = AppleMode.fanqie.accentColor(for: scheme)
                            Image(systemName: "waveform")
                                .font(.headline)
                                .foregroundStyle(fanqieAccent)
                                .frame(width: 34, height: 34)
                                .background(fanqieAccent.opacity(0.16), in: Circle())
                                .accessibilityHidden(true)
                        }

                        VStack(alignment: .leading, spacing: 2) {
                            Text(bookTitle)
                                .font(.subheadline.weight(.semibold))
                                .lineLimit(1)
                            if !isCompact && !typeSize.isAccessibilitySize {
                                Text(subtitle)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                        }
                    }
                    .frame(minWidth: 44, maxWidth: .infinity, minHeight: 44, alignment: .leading)
                    .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("\(bookTitle)，\(subtitle)")
                .accessibilityHint("返回阅读器")

                Button {
                    store.ttsEngine.togglePause()
                } label: {
                    Image(systemName: store.ttsEngine.isPaused ? "play.fill" : "pause.fill")
                        .font(.title3)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(store.ttsEngine.isPaused ? "继续朗读" : "暂停朗读")

                Button {
                    store.ttsEngine.stop()
                } label: {
                    Image(systemName: "xmark")
                        .font(.caption.weight(.semibold))
                        .foregroundStyle(.secondary)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("停止听书")
            }
            .padding(.horizontal, isCompact ? 4 : 14)
            .padding(.vertical, isInlineAccessory ? 0 : 6)

            if isInlineAccessory {
                row
            } else {
                row
                    .adaptiveChrome(.regularMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Color.appHairline, lineWidth: 0.5))
                    .padding(.horizontal, 14)
                    .padding(.bottom, 8)
            }
        }
    }
}

#if os(macOS)
/// Persistent macOS `MenuBarExtra` popover for Ximalaya & Fanqie TTS audio controls.
public struct MenuBarAudioPopover: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    public let onBringMainWindowFront: () -> Void

    public init(onBringMainWindowFront: @escaping () -> Void) {
        self.onBringMainWindowFront = onBringMainWindowFront
    }

    private var preferTTS: Bool {
        store.ttsEngine.isSpeaking && !store.audioEngine.isPlaying
    }

    private var ttsDisplayTitle: String {
        if let title = store.activeTTSChapter?.bookTitle, !title.isEmpty { return title }
        if !store.activeTTSBookTitle.isEmpty { return store.activeTTSBookTitle }
        if let title = store.activeReaderCard?.title, !title.isEmpty { return title }
        return "番茄听书"
    }

    private var ttsDisplaySubtitle: String {
        let chapterTitle = store.activeTTSChapter?.title ?? ""
        let engineLabel = store.ttsEngine.activeEngineLabel
        if !chapterTitle.isEmpty {
            return "\(chapterTitle) · \(engineLabel)"
        }
        return engineLabel
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if !preferTTS, let session = store.audioEngine.session {
                HStack(spacing: 12) {
                    AsyncCoverImage(url: session.cover, source: session.source, mediaID: session.id, maxPixels: 160)
                        .frame(width: 52, height: 52)
                        .clipShape(RoundedRectangle(cornerRadius: 10, style: .continuous))
                    VStack(alignment: .leading, spacing: 3) {
                        Text(session.subtitle.isEmpty ? session.title : session.subtitle)
                            .font(.subheadline.weight(.semibold))
                            .lineLimit(1)
                        Text(session.title)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    Spacer()
                }

                MenuBarAudioProgress(engine: store.audioEngine)

                HStack {
                    Button { store.audioEngine.skip(by: -15) } label: {
                        Image(systemName: "gobackward.15")
                            .frame(minWidth: 28, minHeight: 28)
                    }
                    .accessibilityLabel("后退 15 秒")
                    Spacer()
                    Button { store.audioEngine.togglePlayPause() } label: {
                        Image(systemName: store.audioEngine.isPlaying ? "pause.fill" : "play.fill")
                            .font(.title3)
                            .frame(minWidth: 28, minHeight: 28)
                    }
                    .accessibilityLabel(store.audioEngine.isPlaying ? "暂停播放" : "继续播放")
                    Spacer()
                    Button { store.audioEngine.skip(by: 30) } label: {
                        Image(systemName: "goforward.30")
                            .frame(minWidth: 28, minHeight: 28)
                    }
                    .accessibilityLabel("前进 30 秒")
                    Spacer()
                    Menu {
                        Picker("播放倍速", selection: Binding(
                            get: { store.audioEngine.playbackRate },
                            set: { rate in
                                store.audioEngine.setRate(rate)
                                var rule = store.preferences.ximalayaAlbumRules[session.id] ?? AlbumAudioRule()
                                rule.playbackRate = rate
                                store.updateXimalayaAlbumRule(albumID: session.id, rule: rule)
                            }
                        )) {
                            PlaybackSpeed.options(PlaybackSpeed.audio)
                        }
                    } label: {
                        Text(PlaybackSpeed.label(store.audioEngine.playbackRate))
                            .frame(minWidth: 28, minHeight: 28)
                            .contentShape(Rectangle())
                    }
                    .accessibilityLabel("播放倍速")
                    .accessibilityValue(PlaybackSpeed.label(store.audioEngine.playbackRate, spoken: true))
                    .fixedSize()
                }
                .buttonStyle(.plain)
            } else if store.ttsEngine.isSpeaking {
                let bookTitle = ttsDisplayTitle
                let subtitle = ttsDisplaySubtitle
                VStack(alignment: .leading, spacing: 10) {
                    Button {
                        store.openActiveTTSReader()
                        onBringMainWindowFront()
                    } label: {
                        HStack(spacing: 10) {
                            let fanqieAccent = AppleMode.fanqie.accentColor(for: scheme)
                            Image(systemName: "waveform")
                                .font(.headline)
                                .foregroundStyle(fanqieAccent)
                                .frame(width: 32, height: 32)
                                .background(fanqieAccent.opacity(0.16), in: Circle())
                                .accessibilityHidden(true)
                            VStack(alignment: .leading, spacing: 2) {
                                Text(bookTitle)
                                    .font(.subheadline.weight(.semibold))
                                    .lineLimit(1)
                                Text(subtitle)
                                    .font(.caption)
                                    .foregroundStyle(.secondary)
                                    .lineLimit(1)
                            }
                            Spacer()
                            Image(systemName: "chevron.right")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(.secondary)
                                .accessibilityHidden(true)
                        }
                        .frame(maxWidth: .infinity, alignment: .leading)
                        .contentShape(Rectangle())
                    }
                    .buttonStyle(.plain)
                    .accessibilityLabel("\(bookTitle)，\(subtitle)")
                    .accessibilityHint("返回阅读器")

                    HStack {
                        Button(store.ttsEngine.isPaused ? "继续朗读" : "暂停朗读") {
                            store.ttsEngine.togglePause()
                        }
                        Spacer()
                        Button("停止") {
                            store.ttsEngine.stop()
                        }
                    }
                }
            } else {
                Text("当前没有正在播放的有声书或听书")
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            }

            Divider()

            HStack {
                Button("打开主窗口") {
                    onBringMainWindowFront()
                }
                Spacer()
                AirPlayRouteButton()
                    .accessibilityLabel("隔空播放")
            }
        }
        .padding(16)
        .frame(width: 290)
    }
}

private struct MenuBarAudioProgress: View {
    let engine: AudioPlaybackEngine

    var body: some View {
        ProgressView(value: engine.durationSec > 0 ? min(1, engine.currentTimeSec / engine.durationSec) : 0)
    }
}
#endif
