import MyDouyinKit
import SwiftUI

/// Fullscreen Apple Music / Podcasts style audio player for Ximalaya audiobooks.
public struct XimalayaPlayerView: View {
    @Environment(AppStore.self) private var store
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion
    @Environment(\.dynamicTypeSize) private var dynamicType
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
            GeometryReader { geo in
                let artSize = min(240, max(140, min(geo.size.width - 72, geo.size.height * 0.34)))
                let splitControls = geo.size.width < 360 || dynamicType >= .xxLarge
                ScrollView {
                    VStack(spacing: 20) {
                        if let session {
                            Spacer(minLength: 4)

                            AsyncCoverImage(url: session.cover, source: session.source, mediaID: session.id, maxPixels: 640)
                                .frame(width: artSize, height: artSize)
                                .clipShape(RoundedRectangle(cornerRadius: 20, style: .continuous))
                                .shadow(color: .black.opacity(engine.isPlaying ? 0.25 : 0.12), radius: engine.isPlaying ? 24 : 10, y: 10)
                                .scaleEffect(reduceMotion ? 1.0 : (engine.isPlaying ? 1.03 : 0.95))
                                .animation(reduceMotion ? nil : .spring(response: 0.35, dampingFraction: 0.78), value: engine.isPlaying)

                            VStack(spacing: 6) {
                                Text(session.subtitle.isEmpty ? session.title : session.subtitle)
                                    .font(.title3.weight(.bold))
                                    .multilineTextAlignment(.center)
                                    .lineLimit(dynamicType.isAccessibilitySize ? nil : 2)
                                Text([session.title, session.author].filter { !$0.isEmpty }.joined(separator: " · "))
                                    .font(.subheadline)
                                    .foregroundStyle(.secondary)
                                    .multilineTextAlignment(.center)
                                    .lineLimit(dynamicType.isAccessibilitySize ? nil : 2)
                                if let errMsg = engine.errorMessage, !errMsg.isEmpty {
                                    Label(errMsg, systemImage: "exclamationmark.triangle.fill")
                                        .font(.caption)
                                        .foregroundStyle(Color.semanticError(for: scheme))
                                        .multilineTextAlignment(.center)
                                        .padding(.top, 4)
                                }
                            }
                            .padding(.horizontal, 24)

                            XimalayaTimelineBar(
                                engine: engine,
                                tint: AppleMode.ximalaya.accentColor(for: scheme),
                                isScrubbing: $isScrubbing,
                                scrubTime: $scrubTime
                            )
                            .padding(.horizontal, splitControls ? 16 : 28)

                            transport(session, split: splitControls)
                            utilities(session, split: splitControls)
                                .padding(.top, 4)
                            Spacer(minLength: 12)
                        } else {
                            ContentUnavailableView("当前没有正在收听的有声书", systemImage: "headphones")
                        }
                    }
                    .frame(maxWidth: .infinity, minHeight: geo.size.height)
                }
            }
            .navigationTitle("正在收听")
            .toolbar {
                ToolbarItem(placement: .confirmationAction) {
                    Button("收起") { onClose() }
                }
            }
            .navigationDestination(isPresented: $showTranscript) {
                transcriptList
            }
            .navigationDestination(isPresented: $showEpisodes) {
                episodesList
            }
            .storeToastHost(bottomInset: 16)
        }
        #if os(macOS)
        .frame(minWidth: 420, minHeight: 580)
        #endif
    }

    private func transport(_ session: CorePlaySession, split: Bool) -> some View {
        VStack(spacing: 8) {
            HStack(spacing: split ? 24 : 16) {
                if !split { skipButton(forward: false) }
                Button { engine.onPreviousTrackRequested?() } label: {
                    transportIcon("backward.end.fill")
                }
                .disabled(session.previousEpisode == nil)
                .accessibilityLabel("上一集")

                Button { engine.togglePlayPause() } label: {
                    Image(systemName: engine.isPlaying ? "pause.circle.fill" : "play.circle.fill")
                        .font(.system(size: min(playIconSize, 80)))
                        .foregroundStyle(AppleMode.ximalaya.accentColor(for: scheme))
                        .frame(minWidth: 60, minHeight: 60)
                        .contentShape(Circle())
                }
                .accessibilityLabel(engine.isPlaying ? "暂停" : "播放")

                Button { engine.onNextTrackRequested?() } label: {
                    transportIcon("forward.end.fill")
                }
                .disabled(session.nextEpisode == nil)
                .accessibilityLabel("下一集")
                if !split { skipButton(forward: true) }
            }
            if split {
                HStack(spacing: 56) {
                    skipButton(forward: false)
                    skipButton(forward: true)
                }
            }
        }
        .buttonStyle(.plain)
    }

    private func transportIcon(_ symbol: String) -> some View {
        Image(systemName: symbol)
            .font(.title2)
            .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
            .frame(minWidth: 44, minHeight: 44)
            .contentShape(Rectangle())
    }

    private func skipButton(forward: Bool) -> some View {
        Button { engine.skip(by: forward ? 30 : -15) } label: {
            transportIcon(forward ? "goforward.30" : "gobackward.15")
        }
        .accessibilityLabel(forward ? "前进 30 秒" : "后退 15 秒")
    }

    private func utilities(_ session: CorePlaySession, split: Bool) -> some View {
        let layout = split ? AnyLayout(VStackLayout(spacing: 8)) : AnyLayout(HStackLayout(spacing: 12))
        return layout {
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
                        PlaybackSpeed.options(PlaybackSpeed.audio)
                    }
                } label: {
                    Text(PlaybackSpeed.label(engine.playbackRate))
                        .font(.subheadline.weight(.semibold).monospacedDigit())
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .accessibilityLabel("播放倍速")
                .accessibilityValue(PlaybackSpeed.label(engine.playbackRate, spoken: true))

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
                        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                        .foregroundStyle(sleepActive ? AppleMode.ximalaya.accentColor(for: scheme) : .primary)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .accessibilityLabel("定时关闭")
                .accessibilityValue(sleepActive ? (engine.sleepTimerMode == -1 ? "播完本集后停止" : "\(engine.sleepTimerMode) 分钟后停止") : "已关闭")
            }
            HStack(spacing: 12) {
                Button { showTranscript = true } label: {
                    Image(systemName: "quote.bubble")
                        .font(.title3)
                        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .disabled(engine.transcriptCues.isEmpty)
                .accessibilityLabel("音频文稿")

                Button { showEpisodes = true } label: {
                    Image(systemName: "list.bullet")
                        .font(.title3)
                        .dynamicTypeSize(...DynamicTypeSize.xxxLarge)
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel("专辑选集")

                AirPlayRouteButton()
                    .frame(minWidth: 44, minHeight: 44)
                    .accessibilityLabel("隔空播放")
            }
        }
    }

    private var transcriptList: some View {
        List(engine.transcriptCues.indices, id: \.self) { idx in
            let cue = engine.transcriptCues[idx]
            let current = idx == engine.activeCueIndex
            Button {
                engine.seek(to: cue.startSec)
            } label: {
                HStack(alignment: .top, spacing: 8) {
                    VStack(alignment: .leading, spacing: 4) {
                        Text(MediaFormatting.duration(Int(cue.startSec)))
                            .font(.caption2.monospacedDigit())
                            .foregroundStyle(.secondary)
                        Text(cue.primaryText)
                            .font(.body)
                            .fontWeight(current ? .semibold : .regular)
                            .foregroundStyle(current ? Color.accentColor : .primary)
                    }
                    Spacer(minLength: 4)
                    if current {
                        Image(systemName: "waveform")
                            .font(.caption)
                            .foregroundStyle(Color.accentColor)
                            .accessibilityHidden(true)
                    }
                }
                .padding(.vertical, 4)
                .contentShape(Rectangle())
            }
            .buttonStyle(.plain)
            .accessibilityAddTraits(current ? .isSelected : [])
        }
        .navigationTitle("音频文稿")
    }

    private var episodesList: some View {
        ScrollViewReader { proxy in
            List(session?.episodes ?? [], id: \.stableID) { ep in
                let current = ep.index == session?.currentEpisodeIndex
                Button {
                    showEpisodes = false
                    if let session {
                        Task { await store.playXimalaya(card: session.asCard, episodeIndex: ep.index, episodeId: ep.id) }
                    }
                } label: {
                    HStack {
                        Text(ep.title.isEmpty ? "第 \(ep.index + 1) 集" : ep.title)
                            .fontWeight(current ? .bold : .regular)
                            .foregroundStyle(current ? Color.accentColor : .primary)
                        Spacer()
                        if current {
                            Image(systemName: "checkmark")
                                .font(.caption.weight(.semibold))
                                .foregroundStyle(Color.accentColor)
                                .accessibilityHidden(true)
                        }
                    }
                    .contentShape(Rectangle())
                }
                .id(ep.index)
                .accessibilityAddTraits(current ? .isSelected : [])
            }
            .onAppear {
                if let currentIndex = session?.currentEpisodeIndex {
                    proxy.scrollTo(currentIndex, anchor: .center)
                }
            }
        }
        .navigationTitle("专辑选集")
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

            ViewThatFits(in: .horizontal) {
                HStack {
                    elapsed.fixedSize()
                    Spacer(minLength: 8)
                    remaining.fixedSize()
                }
                VStack(alignment: .leading, spacing: 4) {
                    elapsed
                    remaining
                }
                .frame(maxWidth: .infinity, alignment: .leading)
            }
            .font(.caption.monospacedDigit())
            .foregroundStyle(.secondary)
            if let rem = engine.sleepTimerRemainingSec {
                Label(rem < 0 ? "播完本集停" : "定时 \(MediaFormatting.duration(rem))", systemImage: "moon.zzz.fill")
                    .font(.caption.monospacedDigit())
                    .foregroundStyle(Color.semanticWarning(for: scheme))
            }
        }
    }

    private var elapsed: Text {
        Text(MediaFormatting.duration(Int(isScrubbing ? scrubTime : engine.currentTimeSec)))
    }

    private var remaining: Text {
        Text("-\(MediaFormatting.duration(max(0, Int(engine.durationSec - engine.currentTimeSec))))")
    }
}
