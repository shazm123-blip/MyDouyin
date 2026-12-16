import MyDouyinKit
import SwiftUI

/// Cross-mode floating mini audio bar (for Ximalaya audiobooks & Fanqie TTS).
public struct MiniAudioBar: View {
    @Environment(AppStore.self) private var store

    public var isInlineAccessory: Bool = false
    public let onExpand: () -> Void

    public init(isInlineAccessory: Bool = false, onExpand: @escaping () -> Void) {
        self.isInlineAccessory = isInlineAccessory
        self.onExpand = onExpand
    }

    public var body: some View {
        if let session = store.audioEngine.session {
            let row = HStack(spacing: 12) {
                AsyncCoverImage(url: session.cover, source: session.source, maxPixels: 140)
                    .frame(width: 36, height: 36)
                    .clipShape(RoundedRectangle(cornerRadius: 8, style: .continuous))

                VStack(alignment: .leading, spacing: 2) {
                    Text(session.subtitle.isEmpty ? session.title : session.subtitle)
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(1)
                    Text(session.title)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                Spacer(minLength: 8)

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
                    store.audioEngine.stop()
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
            .padding(.horizontal, 14)
            .padding(.vertical, isInlineAccessory ? 4 : 6)
            .contentShape(Rectangle())
            .onTapGesture { onExpand() }

            if isInlineAccessory {
                row
            } else {
                row
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
                    .overlay(RoundedRectangle(cornerRadius: 16, style: .continuous).strokeBorder(Color.appHairline, lineWidth: 0.5))
                    .shadow(color: .black.opacity(0.12), radius: 10, y: 4)
                    .padding(.horizontal, 14)
                    .padding(.bottom, 8)
            }
        } else if store.ttsEngine.isSpeaking {
            let row = HStack(spacing: 12) {
                Image(systemName: "waveform")
                    .font(.headline)
                    .foregroundStyle(.orange)
                    .frame(width: 34, height: 34)
                    .background(Color.orange.opacity(0.16), in: Circle())
                    .accessibilityHidden(true)

                VStack(alignment: .leading, spacing: 2) {
                    Text(store.activeReaderCard?.title ?? "番茄听书")
                        .font(.subheadline.weight(.semibold))
                        .lineLimit(1)
                    Text(store.ttsEngine.activeEngineLabel)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                        .lineLimit(1)
                }

                Spacer()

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
            .padding(.horizontal, 14)
            .padding(.vertical, isInlineAccessory ? 4 : 6)

            if isInlineAccessory {
                row
            } else {
                row
                    .background(.regularMaterial, in: RoundedRectangle(cornerRadius: 16, style: .continuous))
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
    public let onBringMainWindowFront: () -> Void

    public init(onBringMainWindowFront: @escaping () -> Void) {
        self.onBringMainWindowFront = onBringMainWindowFront
    }

    public var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if let session = store.audioEngine.session {
                HStack(spacing: 12) {
                    AsyncCoverImage(url: session.cover, source: session.source, maxPixels: 160)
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
                    Menu(String(format: "%.2gx", store.audioEngine.playbackRate)) {
                        ForEach([0.75, 1.0, 1.25, 1.5, 2.0, 2.5, 3.0], id: \.self) { rate in
                            Button(String(format: "%.2gx", rate)) { store.audioEngine.setRate(rate) }
                        }
                    }
                    .fixedSize()
                }
                .buttonStyle(.plain)
            } else if store.ttsEngine.isSpeaking {
                VStack(alignment: .leading, spacing: 8) {
                    Label(store.activeReaderCard?.title ?? "番茄听书进行中", systemImage: "waveform")
                        .font(.subheadline.weight(.semibold))
                    Text(store.ttsEngine.activeEngineLabel)
                        .font(.caption)
                        .foregroundStyle(.secondary)
                    HStack {
                        Button(store.ttsEngine.isPaused ? "继续朗读" : "暂停朗读") {
                            store.ttsEngine.togglePause()
                        }
                        Spacer()
                        Button("停止", role: .destructive) {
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
