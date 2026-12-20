import MyDouyinKit
import SwiftUI

/// Fullscreen Apple Music / Podcasts style audio player for Ximalaya audiobooks.
public struct XimalayaPlayerView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @ScaledMetric(relativeTo: .largeTitle) private var playIconSize: CGFloat = 56

    public let onClose: () -> Void

    @State private var showTranscript = false
    @State private var showEpisodes = false
    @State private var isScrubbing = false
    @State private var scrubTime: Double = 0

    public init(onClose: @escaping () -> Void) {
        self.onClose = onClose
    }

    private var engine: AudioPlaybackEngine { store.audioEngine }
    private var session: CorePlaySession? { engine.session }

    public var body: some View {
        NavigationStack {
            VStack(spacing: 22) {
                if let session {
                    Spacer(minLength: 8)

                    AsyncCoverImage(url: session.cover, source: session.source, maxPixels: 680)
                        .frame(width: 240, height: 240)
                        .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
                        .shadow(color: .black.opacity(engine.isPlaying ? 0.25 : 0.12), radius: engine.isPlaying ? 24 : 10, y: 10)
                        .scaleEffect(reduceMotion ? 1.0 : (engine.isPlaying ? 1.03 : 0.95))
                        .animation(reduceMotion ? nil : .spring(response: 0.35, dampingFraction: 0.78), value: engine.isPlaying)

                    VStack(spacing: 6) {
                        Text(session.subtitle.isEmpty ? session.title : session.subtitle)
                            .font(.title3.weight(.bold))
                            .multilineTextAlignment(.center)
                            .lineLimit(2)
                        Text([session.title, session.author].filter { !$0.isEmpty }.joined(separator: " · "))
                            .font(.subheadline)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                        if let errMsg = engine.errorMessage, !errMsg.isEmpty {
                            Label(errMsg, systemImage: "exclamationmark.triangle.fill")
                                .font(.caption)
                                .foregroundStyle(.red)
                                .multilineTextAlignment(.center)
                                .padding(.top, 4)
                        }
                    }
                    .padding(.horizontal, 24)

                    // Scrubber
                    XimalayaTimelineBar(
                        engine: engine,
                        tint: AppleMode.ximalaya.accentColor(for: scheme),
                        isScrubbing: $isScrubbing,
                        scrubTime: $scrubTime
                    )
                    .padding(.horizontal, 28)

                    // Transport controls (44x44pt minimum touch targets + VoiceOver labels)
                    HStack(spacing: 16) {
                        Button { engine.skip(by: -15) } label: {
                            Image(systemName: "gobackward.15")
                                .font(.title2)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("后退 15 秒")

                        Button { engine.onPreviousTrackRequested?() } label: {
                            Image(systemName: "backward.end.fill")
                                .font(.title2)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("上一集")

                        Button { engine.togglePlayPause() } label: {
                            Image(systemName: engine.isPlaying ? "pause.circle.fill" : "play.circle.fill")
                                .font(.system(size: min(playIconSize, 80)))
                                .foregroundStyle(AppleMode.ximalaya.accentColor(for: scheme))
                                .frame(minWidth: 60, minHeight: 60)
                                .contentShape(Circle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(engine.isPlaying ? "暂停" : "播放")

                        Button { engine.onNextTrackRequested?() } label: {
                            Image(systemName: "forward.end.fill")
                                .font(.title2)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("下一集")

                        Button { engine.skip(by: 30) } label: {
                            Image(systemName: "goforward.30")
                                .font(.title2)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("前进 30 秒")
                    }

                    // Bottom utility bar: Speed, Sleep Timer, Transcript, Episodes, AirPlay 2
                    HStack(spacing: 12) {
                        Menu {
                            Picker("播放倍速", selection: Binding(
                                get: { engine.playbackRate },
                                set: { rate in
                                    engine.setRate(rate)
                                    var rule = store.preferences.ximalayaAlbumRules[session.id] ?? AlbumAudioRule()
                                    rule.playbackRate = rate
                                    store.updateXimalayaAlbumRule(albumID: session.id, rule: rule)
                                }
                            )) {
                                ForEach([0.75, 1.0, 1.25, 1.5, 1.75, 2.0, 2.5, 3.0], id: \.self) { rate in
                                    Text(String(format: "%.2gx", rate)).tag(rate)
                                }
                            }
                        } label: {
                            Text(String(format: "%.2gx", engine.playbackRate))
                                .font(.subheadline.weight(.semibold).monospacedDigit())
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .accessibilityLabel("播放倍速 \(String(format: "%.2gx", engine.playbackRate))")

                        let sleepActive = engine.sleepTimerMode != 0
                        Menu {
                            Picker("定时关闭", selection: Binding(
                                get: { engine.sleepTimerMode },
                                set: { engine.setSleepTimer(minutes: $0) }
                            )) {
                                Text("关闭定时").tag(0)
                                Text("15 分钟后停止").tag(15)
                                Text("30 分钟后停止").tag(30)
                                Text("60 分钟后停止").tag(60)
                                Text("播完本集后停止").tag(-1)
                            }
                        } label: {
                            Image(systemName: sleepActive ? "moon.zzz.fill" : "moon.zzz")
                                .font(.title3)
                                .foregroundStyle(sleepActive ? AppleMode.ximalaya.accentColor(for: scheme) : .primary)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .accessibilityLabel("定时关闭")
                        .accessibilityValue(sleepActive ? (engine.sleepTimerMode == -1 ? "播完本集后停止" : "\(engine.sleepTimerMode) 分钟后停止") : "已关闭")

                        Button { showTranscript = true } label: {
                            Image(systemName: "quote.bubble")
                                .font(.title3)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .disabled(engine.transcriptCues.isEmpty)
                        .accessibilityLabel("音频文稿")

                        Button { showEpisodes = true } label: {
                            Image(systemName: "list.bullet")
                                .font(.title3)
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("专辑选集")

                        AirPlayRouteButton()
                            .frame(minWidth: 44, minHeight: 44)
                    }
                    .padding(.top, 4)

                    Spacer(minLength: 12)
                } else {
                    ContentUnavailableView("当前没有正在收听的有声书", systemImage: "headphones")
                }
            }
            .navigationTitle("正在收听")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("收起") { onClose() }
                }
            }
            .sheet(isPresented: $showTranscript) {
                transcriptSheet
            }
            .sheet(isPresented: $showEpisodes) {
                episodesSheet
            }
        }
        #if os(macOS)
        .frame(minWidth: 420, minHeight: 580)
        #endif
    }

    private var transcriptSheet: some View {
        NavigationStack {
            List(Array(engine.transcriptCues.enumerated()), id: \.offset) { idx, cue in
                Button {
                    engine.seek(to: cue.startSec)
                } label: {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(MediaFormatting.duration(Int(cue.startSec)))
                            .font(.caption2.monospacedDigit())
                            .foregroundStyle(.secondary)
                        Text(cue.primaryText)
                            .font(.body)
                            .fontWeight(idx == engine.activeCueIndex ? .semibold : .regular)
                            .foregroundStyle(idx == engine.activeCueIndex ? Color.accentColor : .primary)
                    }
                    .padding(.vertical, 4)
                }
                .buttonStyle(.plain)
            }
            .navigationTitle("音频文稿")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("关闭") { showTranscript = false }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 380, minHeight: 460)
        #endif
    }

    private var episodesSheet: some View {
        NavigationStack {
            List(session?.episodes ?? []) { ep in
                Button {
                    showEpisodes = false
                    if let session {
                        Task { await store.playXimalaya(card: session.asCard, episodeIndex: ep.index, episodeId: ep.id) }
                    }
                } label: {
                    HStack {
                        Text(ep.title.isEmpty ? "第 \(ep.index + 1) 集" : ep.title)
                            .fontWeight(ep.index == session?.currentEpisodeIndex ? .bold : .regular)
                            .foregroundStyle(ep.index == session?.currentEpisodeIndex ? Color.accentColor : .primary)
                        Spacer()
                    }
                }
            }
            .navigationTitle("专辑选集")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("关闭") { showEpisodes = false }
                }
            }
        }
        #if os(macOS)
        .frame(minWidth: 380, minHeight: 460)
        #endif
    }
}

private struct XimalayaTimelineBar: View {
    @Environment(\.colorScheme) private var scheme
    let engine: AudioPlaybackEngine
    let tint: Color
    @Binding var isScrubbing: Bool
    @Binding var scrubTime: Double

    var body: some View {
        VStack(spacing: 6) {
            Slider(
                value: Binding(
                    get: { isScrubbing ? scrubTime : engine.currentTimeSec },
                    set: { scrubTime = $0 }
                ),
                in: 0...max(engine.durationSec, 1),
                onEditingChanged: { editing in
                    isScrubbing = editing
                    if !editing { engine.seek(to: scrubTime) }
                }
            )
            .tint(tint)
            .accessibilityLabel("播放进度")

            HStack {
                Text(MediaFormatting.duration(Int(isScrubbing ? scrubTime : engine.currentTimeSec)))
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
                Spacer()
                if let rem = engine.sleepTimerRemainingSec {
                    Label(rem < 0 ? "播完本集停" : "定时 \(MediaFormatting.duration(rem))", systemImage: "moon.zzz.fill")
                        .font(.caption.monospacedDigit())
                        .foregroundStyle(Color.semanticWarning(for: scheme))
                }
                Spacer()
                Text("-\(MediaFormatting.duration(max(0, Int(engine.durationSec - engine.currentTimeSec))))")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(.secondary)
            }
        }
    }
}
