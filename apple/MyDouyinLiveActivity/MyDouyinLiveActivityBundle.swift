import ActivityKit
import AppIntents
import MyDouyinActivityShared
import SwiftUI
import WidgetKit

@main
struct MyDouyinLiveActivityBundle: WidgetBundle {
    var body: some Widget {
        MyDouyinLiveActivityWidget()
    }
}

private extension Color {
    init(activityHex hex: UInt32) {
        let c = ActivityColorMath.sRGBComponents(hex: hex)
        self.init(.sRGB, red: c.red, green: c.green, blue: c.blue, opacity: 1.0)
    }
}

/// Zero-App-Groups Live Activity supporting Dynamic Island (Compact, Minimal + 28pt landscape circle, Expanded)
/// and Lock Screen / StandBy for Ximalaya / Fanqie TTS audio and Bilibili / Fanqie offline downloads.
struct MyDouyinLiveActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: MyDouyinActivityAttributes.self) { context in
            LockScreenLiveActivityView(context: context)
                .widgetURL(deepLinkURL(for: context.attributes.kind))
        } dynamicIsland: { context in
            DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    Image(systemName: leadingIcon(for: context))
                        .font(.title3.weight(.semibold))
                        .foregroundStyle(accentColor(context))
                        .frame(width: 34, height: 34)
                        .background(accentColor(context).opacity(0.18), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                }

                DynamicIslandExpandedRegion(.trailing) {
                    if context.attributes.kind == .audio {
                        Button(intent: ToggleAudioPlaybackIntent()) {
                            Image(systemName: actionIcon(for: context))
                                .font(.title3.weight(.semibold))
                                .foregroundStyle(Color(red: 0.07, green: 0.07, blue: 0.08))
                                .frame(width: 34, height: 34)
                                .background(accentColor(context), in: Circle())
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel(actionAccessibilityLabel(for: context))
                    } else {
                        Link(destination: actionURL(for: context.attributes.kind)) {
                            Image(systemName: actionIcon(for: context))
                                .font(.title3.weight(.semibold))
                                .foregroundStyle(Color(red: 0.07, green: 0.07, blue: 0.08))
                                .frame(width: 34, height: 34)
                                .background(accentColor(context), in: Circle())
                                .frame(minWidth: 44, minHeight: 44)
                                .contentShape(Rectangle())
                        }
                        .accessibilityLabel(actionAccessibilityLabel(for: context))
                    }
                }

                DynamicIslandExpandedRegion(.center) {
                    VStack(alignment: .leading, spacing: 2) {
                        Text(context.state.title)
                            .font(.subheadline.weight(.semibold))
                            .foregroundStyle(.white)
                            .lineLimit(1)
                        Text(context.state.subtitle)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    .frame(maxWidth: .infinity, alignment: .leading)
                }

                DynamicIslandExpandedRegion(.bottom) {
                    HStack(spacing: 8) {
                        if context.attributes.kind == .audio,
                           context.state.isPlaying,
                           let start = context.state.timerStartDate,
                           let end = context.state.timerEndDate,
                           end > start {
                            ProgressView(timerInterval: start...end, countsDown: false) {
                                EmptyView()
                            } currentValueLabel: {
                                EmptyView()
                            }
                            .tint(accentColor(context))
                            Text(timerInterval: start...end, countsDown: true)
                                .font(.caption2.weight(.semibold).monospacedDigit())
                                .foregroundStyle(.secondary)
                                .frame(minWidth: 36, alignment: .trailing)
                        } else {
                            ProgressView(value: context.state.progress)
                                .tint(accentColor(context))
                            Text(context.state.trailingText)
                                .font(.caption2.weight(.semibold).monospacedDigit())
                                .foregroundStyle(.secondary)
                        }
                    }
                    .padding(.top, 4)
                }
            } compactLeading: {
                CompactLeadingView(context: context)
            } compactTrailing: {
                CompactTrailingView(context: context)
            } minimal: {
                MinimalLiveActivityView(context: context)
            }
            .keylineTint(accentColor(context))
            .widgetURL(deepLinkURL(for: context.attributes.kind))
        }
    }

    private func leadingIcon(for context: ActivityViewContext<MyDouyinActivityAttributes>) -> String {
        switch context.attributes.kind {
        case .audio:
            context.state.isPlaying ? "waveform" : "headphones"
        case .download:
            "arrow.down.circle.fill"
        }
    }

    private func actionIcon(for context: ActivityViewContext<MyDouyinActivityAttributes>) -> String {
        switch context.attributes.kind {
        case .audio:
            context.state.isPlaying ? "pause.fill" : "play.fill"
        case .download:
            "folder.fill"
        }
    }

    private func actionAccessibilityLabel(for context: ActivityViewContext<MyDouyinActivityAttributes>) -> String {
        switch context.attributes.kind {
        case .audio:
            context.state.isPlaying ? "暂停播放" : "继续播放"
        case .download:
            "打开离线缓存"
        }
    }

    private func deepLinkURL(for kind: MyDouyinActivityAttributes.ActivityKind) -> URL {
        switch kind {
        case .audio: URL(string: "mydouyin://audio/open")!
        case .download: URL(string: "mydouyin://downloads")!
        }
    }

    private func actionURL(for kind: MyDouyinActivityAttributes.ActivityKind) -> URL {
        switch kind {
        case .audio: URL(string: "mydouyin://audio/toggle")!
        case .download: URL(string: "mydouyin://downloads")!
        }
    }

    private func accentColor(_ context: ActivityViewContext<MyDouyinActivityAttributes>) -> Color {
        Color(activityHex: context.state.accentHex)
    }
}

private struct CompactLeadingView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>

    private var accessibilityText: String {
        switch context.attributes.kind {
        case .audio:
            "\(context.state.title)，\(context.state.isPlaying ? "正在播放" : "已暂停")"
        case .download:
            "\(context.state.title)，下载进度 \(Int(round(context.state.progress * 100)))%"
        }
    }

    var body: some View {
        let tint = Color(activityHex: context.state.accentHex)
        Image(systemName: context.attributes.kind == .audio ? (context.state.isPlaying ? "waveform" : "headphones") : "arrow.down.circle.fill")
            .font(.caption.weight(.semibold))
            .foregroundStyle(tint)
            .accessibilityLabel(accessibilityText)
    }
}

private struct CompactTrailingView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>

    var body: some View {
        if #available(iOS 27.0, *) {
            AdaptiveCompactTrailingView(context: context)
        } else {
            standardTrailing
        }
    }

    @ViewBuilder
    private var standardTrailing: some View {
        if context.attributes.kind == .audio,
           context.state.isPlaying,
           let start = context.state.timerStartDate,
           let end = context.state.timerEndDate,
           end > start {
            Text(timerInterval: start...end, countsDown: true)
                .font(.caption2.weight(.semibold).monospacedDigit())
                .foregroundStyle(.white)
                .lineLimit(1)
                .frame(maxWidth: 44, alignment: .trailing)
        } else {
            Text(context.state.trailingText)
                .font(.caption2.weight(.semibold).monospacedDigit())
                .foregroundStyle(.white)
                .lineLimit(1)
        }
    }
}

@available(iOS 27.0, *)
private struct AdaptiveCompactTrailingView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>
    @Environment(\.isDynamicIslandLimitedInWidth) private var limitedWidth

    var body: some View {
        if limitedWidth {
            // HIG: avoid duplicating the leading icon on limited-width landscape Dynamic Island.
            EmptyView()
        } else if context.attributes.kind == .audio,
                  context.state.isPlaying,
                  let start = context.state.timerStartDate,
                  let end = context.state.timerEndDate,
                  end > start {
            Text(timerInterval: start...end, countsDown: true)
                .font(.caption2.weight(.semibold).monospacedDigit())
                .foregroundStyle(.white)
                .lineLimit(1)
                .frame(maxWidth: 44, alignment: .trailing)
        } else {
            Text(context.state.trailingText)
                .font(.caption2.weight(.semibold).monospacedDigit())
                .foregroundStyle(.white)
                .lineLimit(1)
        }
    }
}

/// Strictly fits inside a 28pt circular badge (including iPhone landscape limited-width Dynamic Island).
private struct MinimalLiveActivityView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>

    private var accessibilityText: String {
        switch context.attributes.kind {
        case .audio:
            "\(context.state.title)，\(context.state.isPlaying ? "正在播放" : "已暂停")"
        case .download:
            "\(context.state.title)，下载进度 \(Int(round(context.state.progress * 100)))%"
        }
    }

    var body: some View {
        let tint = Color(activityHex: context.state.accentHex)
        ZStack {
            Circle()
                .stroke(tint.opacity(0.28), lineWidth: 2)
            Circle()
                .trim(from: 0, to: max(0.05, context.state.progress))
                .stroke(tint, style: StrokeStyle(lineWidth: 2, lineCap: .round))
                .rotationEffect(.degrees(-90))
            Image(systemName: context.attributes.kind == .audio ? "headphones" : "arrow.down")
                .font(.system(size: 11, weight: .bold))
                .foregroundStyle(.white)
        }
        .frame(width: 24, height: 24)
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilityText)
    }
}

private struct LockScreenLiveActivityView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>
    @Environment(\.colorScheme) private var scheme

    var body: some View {
        let isDark = scheme == .dark
        let tint = Color(activityHex: ActivityColorMath.accessibleHex(darkHex: context.state.accentHex, isDark: isDark))
        HStack(spacing: 12) {
            Image(systemName: context.attributes.kind == .audio ? (context.state.isPlaying ? "waveform" : "headphones") : "arrow.down.circle.fill")
                .font(.title3.weight(.semibold))
                .foregroundStyle(tint)
                .frame(width: 40, height: 40)
                .background(tint.opacity(isDark ? 0.2 : 0.14), in: RoundedRectangle(cornerRadius: 10, style: .continuous))

            VStack(alignment: .leading, spacing: 4) {
                HStack {
                    Text(context.state.title)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.primary)
                        .lineLimit(1)
                    Spacer()
                    if context.attributes.kind == .audio,
                       context.state.isPlaying,
                       let start = context.state.timerStartDate,
                       let end = context.state.timerEndDate,
                       end > start {
                        Text(timerInterval: start...end, countsDown: true)
                            .font(.caption.weight(.semibold).monospacedDigit())
                            .foregroundStyle(.secondary)
                            .frame(minWidth: 42, alignment: .trailing)
                    } else {
                        Text(context.state.trailingText)
                            .font(.caption.weight(.semibold).monospacedDigit())
                            .foregroundStyle(.secondary)
                    }
                }
                Text(context.state.subtitle)
                    .font(.caption)
                    .foregroundStyle(.secondary)
                    .lineLimit(1)
                if context.attributes.kind == .audio,
                   context.state.isPlaying,
                   let start = context.state.timerStartDate,
                   let end = context.state.timerEndDate,
                   end > start {
                    ProgressView(timerInterval: start...end, countsDown: false) {
                        EmptyView()
                    } currentValueLabel: {
                        EmptyView()
                    }
                    .tint(tint)
                } else {
                    ProgressView(value: context.state.progress)
                        .tint(tint)
                }
            }

            if context.attributes.kind == .audio {
                Button(intent: ToggleAudioPlaybackIntent()) {
                    Image(systemName: context.state.isPlaying ? "pause.fill" : "play.fill")
                        .font(.subheadline.weight(.bold))
                        .foregroundStyle(isDark ? Color(red: 0.07, green: 0.07, blue: 0.08) : .white)
                        .frame(width: 34, height: 34)
                        .background(tint, in: Circle())
                        .frame(minWidth: 44, minHeight: 44)
                        .contentShape(Rectangle())
                }
                .buttonStyle(.plain)
                .accessibilityLabel(context.state.isPlaying ? "暂停播放" : "继续播放")
            }
        }
        .padding(14)
        .activitySystemActionForegroundColor(isDark ? .white : .primary)
    }
}
