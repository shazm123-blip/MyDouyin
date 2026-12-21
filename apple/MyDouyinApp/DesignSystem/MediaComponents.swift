import CoreGraphics
import MyDouyinKit
import SwiftUI

extension PlaybackSpeed {
    @MainActor static func options(_ rates: [Double]) -> some View {
        ForEach(rates, id: \.self) { rate in
            Text(label(rate))
                .accessibilityLabel(label(rate, spoken: true))
                .tag(rate)
        }
    }
}

/// Attach to the last card or the bottom of a grid. Visibility follows the
/// actual scroll viewport, even when SwiftUI has laid out offscreen rows.
struct PageBoundary: View {
    let load: @MainActor () async -> Void
    @State private var visible = false

    var body: some View {
        Color.clear
            .allowsHitTesting(false)
            .accessibilityHidden(true)
            .onScrollVisibilityChange(threshold: 0.01) { visible = $0 }
            .task(id: visible) {
                guard visible, !Task.isCancelled else { return }
                await load()
            }
    }
}

/// Downsampled cover image backed by `ImagePipeline` so GPU textures match display size.
public struct AsyncCoverImage: View {
    public let url: String
    public let source: String
    public var maxPixels: Int = 520
    public var alignment: Alignment = .top

    private let mediaID: String
    private let previous: String
    @State private var image: CGImage?
    @State private var loadedID = ""

    public init(url: String, source: String, mediaID: String = "", previous: String = "", maxPixels: Int = 520, alignment: Alignment = .top) {
        self.mediaID = mediaID
        self.previous = previous
        self.url = url
        self.source = source
        self.maxPixels = maxPixels
        self.alignment = alignment
    }

    private func cropAlignment(_ image: CGImage?) -> Alignment {
        // YouTube often pads a 16:9 thumbnail to 4:3. Trim both bars equally
        // while keeping the top of portrait artwork and explicit alignments.
        if source == AppleMode.youtube.rawValue, alignment == .top, let image, image.width > image.height {
            return .center
        }
        return alignment
    }

    public var body: some View {
        let identity = source + "|" + (mediaID.isEmpty ? url : mediaID)
        let rendered = (identity == loadedID ? image : nil)
            ?? ImagePipeline.shared.memoryCover(rawURL: url, source: source, maxPixels: maxPixels)
        // The parent owns the size. A decoded image must not widen its cell.
        Color.appSurfaceControl
            .overlay(alignment: cropAlignment(rendered)) {
                if let image = rendered {
                    Image(decorative: image, scale: 1.0)
                        .resizable()
                        .scaledToFill()
                } else {
                    Image(systemName: AppleMode(rawValue: source)?.sfSymbol ?? "film")
                        .font(.title3)
                        .foregroundStyle(.tertiary)
                        .frame(maxWidth: .infinity, maxHeight: .infinity)
                        .accessibilityHidden(true)
                }
            }
            .clipped()
            .contentShape(Rectangle())
        .task(id: "\(source)|\(mediaID)|\(maxPixels)|\(url)|\(previous)") {
            let cached = ImagePipeline.shared.memoryCover(rawURL: url, source: source, maxPixels: maxPixels)
            if identity != loadedID {
                image = cached
                loadedID = identity
            } else if let cached, image !== cached {
                image = cached
            }
            if cached != nil { return }
            let result = await ImagePipeline.shared.loadCover(rawURL: url, source: source, mediaID: mediaID,
                                                              previous: previous, maxPixels: maxPixels)
            guard !Task.isCancelled else { return }
            if let result, image !== result { image = result }
        }
    }
}

public struct ModeBadgePill: View {
    public let mode: AppleMode
    @Environment(\.colorScheme) private var scheme

    public init(mode: AppleMode) {
        self.mode = mode
    }

    public var body: some View {
        HStack(spacing: 4) {
            Image(systemName: mode.sfSymbol)
                .font(.caption2.weight(.semibold))
            Text(mode.shortName)
                .font(.caption2.weight(.semibold))
        }
        .foregroundStyle(mode.accentColor(for: scheme))
        .padding(.horizontal, 8)
        .padding(.vertical, 3)
        .background(mode.accentColor(for: scheme).opacity(0.14), in: Capsule())
    }
}

public struct MediaCardView: View {
    static func gridColumns(for mode: AppleMode?) -> [GridItem] {
        let minimum: CGFloat = switch mode {
        case .bili, .youtube, nil: 244
        case .hongguo, .fanqie: 128
        case .ximalaya: 148
        }
        return [GridItem(.adaptive(minimum: minimum), spacing: 16, alignment: .top)]
    }

    public let card: CoreMediaCard
    public var aspectRatio: Double? = nil
    public var showModeBadge: Bool = false
    public var onSelect: () -> Void
    public var onPlayDirect: (() -> Void)? = nil
    public var onOpenNewWindow: (() -> Void)? = nil
    public var onRemoveHistory: (() -> Void)? = nil

    @State private var isHovering = false
    @Environment(\.colorScheme) private var scheme
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(
        card: CoreMediaCard,
        aspectRatio: Double? = nil,
        showModeBadge: Bool = false,
        onSelect: @escaping () -> Void,
        onPlayDirect: (() -> Void)? = nil,
        onOpenNewWindow: (() -> Void)? = nil,
        onRemoveHistory: (() -> Void)? = nil
    ) {
        self.card = card
        self.aspectRatio = aspectRatio
        self.showModeBadge = showModeBadge
        self.onSelect = onSelect
        self.onPlayDirect = onPlayDirect
        self.onOpenNewWindow = onOpenNewWindow
        self.onRemoveHistory = onRemoveHistory
    }

    private var ratio: Double {
        aspectRatio ?? card.resolvedAspectRatio
    }

    public var body: some View {
        Button(action: onSelect) {
            VStack(alignment: .leading, spacing: 8) {
                AsyncCoverImage(
                    url: card.cover,
                    source: card.source,
                    mediaID: card.id,
                    maxPixels: ratio >= 1.3 ? 640 : 480,
                    alignment: .top
                )
                .aspectRatio(ratio, contentMode: .fit)
                .clipShape(RoundedRectangle(cornerRadius: 12, style: .continuous))
                .overlay {
                    // Top-left mode badge, top-right duration/badge, bottom progress bar
                    VStack {
                        HStack {
                            if showModeBadge, let mode = card.appleMode {
                                Text(mode.shortName)
                                    .font(.caption2.weight(.semibold))
                                    .foregroundStyle(.white)
                                    .padding(.horizontal, 7)
                                    .padding(.vertical, 3)
                                    .background(.black.opacity(0.62), in: Capsule())
                            }
                            Spacer(minLength: 4)
                            if !card.badge.isEmpty {
                                Text(card.badge)
                                    .font(.caption2.weight(.semibold))
                                    .foregroundStyle(.white)
                                    .padding(.horizontal, 7)
                                    .padding(.vertical, 3)
                                    .background(.black.opacity(0.62), in: Capsule())
                            } else if card.durationSec > 0 {
                                Text(MediaFormatting.duration(card.durationSec))
                                    .font(.caption2.weight(.medium).monospacedDigit())
                                    .foregroundStyle(.white)
                                    .padding(.horizontal, 7)
                                    .padding(.vertical, 3)
                                    .background(.black.opacity(0.62), in: Capsule())
                            }
                        }
                        .padding(8)
                        Spacer(minLength: 0)
                        if card.progressFraction > 0.01 {
                            GeometryReader { geo in
                                ZStack(alignment: .leading) {
                                    Capsule().fill(.white.opacity(0.28))
                                    Capsule()
                                        .fill(card.appleMode?.accentColor(for: scheme) ?? Color.accentColor)
                                        .frame(width: geo.size.width * card.progressFraction)
                                }
                            }
                            .frame(height: 3)
                            .padding(.horizontal, 8)
                            .padding(.bottom, 7)
                        }
                    }
                }
                .overlay(
                    RoundedRectangle(cornerRadius: 12, style: .continuous)
                        .strokeBorder(Color.primary.opacity(isHovering ? 0.28 : 0.08), lineWidth: isHovering ? 1.0 : 0.5)
                )
                .scaleEffect((isHovering && !reduceMotion) ? 1.02 : 1.0)
                .animation(reduceMotion ? nil : .easeOut(duration: 0.14), value: isHovering)

                VStack(alignment: .leading, spacing: 3) {
                    Text(card.title)
                        .font(.subheadline.weight(.medium))
                        .foregroundStyle(.primary)
                        .lineLimit(2)
                        .multilineTextAlignment(.leading)

                    let meta = [card.author, card.subtitle]
                        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
                        .filter { !$0.isEmpty }
                        .joined(separator: " · ")
                    if !meta.isEmpty {
                        Text(meta)
                            .font(.caption)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                }
                .frame(maxWidth: .infinity, alignment: .leading)
                Spacer(minLength: 0)
            }
            .frame(maxHeight: .infinity, alignment: .top)
        }
        .buttonStyle(.plain)
        #if os(macOS)
        .onHover { hovering in isHovering = hovering }
        #else
        .hoverEffect(.highlight)
        #endif
        .contextMenu {
            if let onPlayDirect {
                Button {
                    onPlayDirect()
                } label: {
                    Label(card.appleMode == .fanqie ? "立即阅读" : "立即播放", systemImage: card.appleMode == .fanqie ? "book" : "play.fill")
                }
            }
            if let onOpenNewWindow {
                Button {
                    onOpenNewWindow()
                } label: {
                    Label("在新窗口打开", systemImage: "macwindow.badge.plus")
                }
            }
            if let onRemoveHistory {
                Divider()
                Button(role: .destructive) {
                    onRemoveHistory()
                } label: {
                    Label("从历史记录移除", systemImage: "trash")
                }
            }
        }
    }
}

public struct EpisodeGroupBar: View {
    public let totalCount: Int
    public let groupSize: Int
    @Binding public var selectedGroup: Int
    public let accentColor: Color
    public let onAccentColor: Color
    public let inactiveBackground: Color
    public let inactiveForeground: Color
    public var horizontalPadding: CGFloat = 0

    public init(
        totalCount: Int,
        groupSize: Int,
        selectedGroup: Binding<Int>,
        accentColor: Color,
        onAccentColor: Color,
        inactiveBackground: Color,
        inactiveForeground: Color,
        horizontalPadding: CGFloat = 0
    ) {
        self.totalCount = totalCount
        self.groupSize = max(1, groupSize)
        self._selectedGroup = selectedGroup
        self.accentColor = accentColor
        self.onAccentColor = onAccentColor
        self.inactiveBackground = inactiveBackground
        self.inactiveForeground = inactiveForeground
        self.horizontalPadding = horizontalPadding
    }

    public var body: some View {
        let groupCount = max(1, (totalCount + groupSize - 1) / groupSize)
        let safeGroup = min(max(0, selectedGroup), groupCount - 1)
        ScrollView(.horizontal, showsIndicators: false) {
            HStack(spacing: 8) {
                ForEach(0..<groupCount, id: \.self) { g in
                    let from = g * groupSize + 1
                    let to = min(totalCount, (g + 1) * groupSize)
                    let active = g == safeGroup
                    Button {
                        selectedGroup = g
                    } label: {
                        Text("\(from)-\(to)")
                            .font(.caption.weight(active ? .semibold : .regular).monospacedDigit())
                            .foregroundStyle(active ? onAccentColor : inactiveForeground)
                            .padding(.horizontal, 12)
                            .frame(minHeight: PlatformMetrics.minPillHeight)
                            .contentShape(Capsule())
                            .background(active ? accentColor : inactiveBackground, in: Capsule())
                    }
                    .buttonStyle(.plain)
                    .accessibilityAddTraits(active ? .isSelected : [])
                }
            }
            .padding(.horizontal, horizontalPadding)
        }
    }
}

public struct ToastOverlay: View {
    public let message: String?
    @Environment(\.accessibilityReduceMotion) private var reduceMotion

    public init(message: String?) {
        self.message = message
    }

    public var body: some View {
        if let message, !message.isEmpty {
            Text(message)
                .font(.subheadline.weight(.medium))
                .foregroundStyle(.primary)
                .padding(.horizontal, 16)
                .padding(.vertical, 10)
                .adaptiveChrome(.regularMaterial, in: Capsule())
                .overlay(Capsule().strokeBorder(Color.appHairline, lineWidth: 0.5))
                .shadow(color: .black.opacity(0.14), radius: 12, y: 4)
                .padding(.bottom, 20)
                .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
        }
    }
}

public extension View {
    func toastHost(_ message: String?, bottomInset: CGFloat = 0) -> some View {
        overlay(alignment: .bottom) {
            ToastOverlay(message: message)
                .padding(.bottom, bottomInset)
                .allowsHitTesting(false)
        }
    }
}
