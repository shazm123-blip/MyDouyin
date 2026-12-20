import ActivityKit
import MyDouyinActivityShared
import SwiftUI
import WidgetKit

@main
struct MyDouyinLiveActivityBundle: WidgetBundle {
    var body: some Widget {
        MyDouyinLiveActivityWidget()
    }
}

/// Zero-App-Groups Live Activity supporting Dynamic Island (Compact, Minimal + 28pt landscape circle, Expanded)
/// and Lock Screen / StandBy for Ximalaya / Fanqie TTS audio and Bilibili / Fanqie offline downloads.
struct MyDouyinLiveActivityWidget: Widget {
    var body: some WidgetConfiguration {
        ActivityConfiguration(for: MyDouyinActivityAttributes.self) { context in
            LockScreenLiveActivityView(context: context)
                .activityBackgroundTint(.black.opacity(0.84))
                .activitySystemActionForegroundColor(.white)
                .widgetURL(deepLinkURL(for: context.attributes.kind))
        } dynamicIsland: { context in
            DynamicIsland {
                DynamicIslandExpandedRegion(.leading) {
                    Image(systemName: leadingIcon(for: context))
                        .font(.title3.weight(.semibold))
                        .foregroundStyle(accentColor(context))
                        .frame(width: 34, height: 34)
                        .background(accentColor(context).opacity(0.18), in: ContainerRelativeShape())
                }

                DynamicIslandExpandedRegion(.trailing) {
                    Link(destination: actionURL(for: context.attributes.kind)) {
                        Image(systemName: actionIcon(for: context))
                            .font(.title3.weight(.semibold))
                            .foregroundStyle(Color(red: 0.07, green: 0.07, blue: 0.08))
                            .frame(width: 34, height: 34)
                            .background(accentColor(context), in: Circle())
                    }
                    .accessibilityLabel(actionAccessibilityLabel(for: context))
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
        let hex = context.state.accentHex
        let r = Double((hex >> 16) & 0xFF) / 255.0
        let g = Double((hex >> 8) & 0xFF) / 255.0
        let b = Double(hex & 0xFF) / 255.0
        return Color(.sRGB, red: r, green: g, blue: b, opacity: 1.0)
    }
}

private struct CompactLeadingView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>

    var body: some View {
        let hex = context.state.accentHex
        let tint = Color(.sRGB, red: Double((hex >> 16) & 0xFF) / 255.0, green: Double((hex >> 8) & 0xFF) / 255.0, blue: Double(hex & 0xFF) / 255.0, opacity: 1.0)
        Image(systemName: context.attributes.kind == .audio ? (context.state.isPlaying ? "waveform" : "headphones") : "arrow.down.circle.fill")
            .font(.caption.weight(.semibold))
            .foregroundStyle(tint)
    }
}

private struct CompactTrailingView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>

    var body: some View {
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

/// Strictly fits inside a 28pt circular badge (including iPhone landscape limited-width Dynamic Island).
private struct MinimalLiveActivityView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>

    var body: some View {
        let hex = context.state.accentHex
        let tint = Color(.sRGB, red: Double((hex >> 16) & 0xFF) / 255.0, green: Double((hex >> 8) & 0xFF) / 255.0, blue: Double(hex & 0xFF) / 255.0, opacity: 1.0)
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
    }
}

private struct LockScreenLiveActivityView: View {
    let context: ActivityViewContext<MyDouyinActivityAttributes>

    var body: some View {
        let hex = context.state.accentHex
        let tint = Color(.sRGB, red: Double((hex >> 16) & 0xFF) / 255.0, green: Double((hex >> 8) & 0xFF) / 255.0, blue: Double(hex & 0xFF) / 255.0, opacity: 1.0)
        HStack(spacing: 12) {
            Image(systemName: context.attributes.kind == .audio ? (context.state.isPlaying ? "waveform" : "headphones") : "arrow.down.circle.fill")
                .font(.title3.weight(.semibold))
                .foregroundStyle(tint)
                .frame(width: 40, height: 40)
                .background(tint.opacity(0.18), in: RoundedRectangle(cornerRadius: 10, style: .continuous))

            VStack(alignment: .leading, spacing: 4) {
                HStack {
                    Text(context.state.title)
                        .font(.subheadline.weight(.semibold))
                        .foregroundStyle(.white)
                        .lineLimit(1)
                    Spacer()
                    if context.attributes.kind == .audio,
                       context.state.isPlaying,
                       let start = context.state.timerStartDate,
                       let end = context.state.timerEndDate,
                       end > start {
                        Text(timerInterval: start...end, countsDown: true)
                            .font(.caption.weight(.semibold).monospacedDigit())
                            .foregroundStyle(.white.opacity(0.85))
                            .frame(minWidth: 42, alignment: .trailing)
                    } else {
                        Text(context.state.trailingText)
                            .font(.caption.weight(.semibold).monospacedDigit())
                            .foregroundStyle(.white.opacity(0.85))
                    }
                }
                Text(context.state.subtitle)
                    .font(.caption)
                    .foregroundStyle(.white.opacity(0.7))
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
                Link(destination: URL(string: "mydouyin://audio/toggle")!) {
                    Image(systemName: context.state.isPlaying ? "pause.fill" : "play.fill")
                        .font(.subheadline.weight(.bold))
                        .foregroundStyle(Color(red: 0.07, green: 0.07, blue: 0.08))
                        .frame(width: 34, height: 34)
                        .background(tint, in: Circle())
                }
                .accessibilityLabel(context.state.isPlaying ? "暂停播放" : "继续播放")
            }
        }
        .padding(14)
    }
}
