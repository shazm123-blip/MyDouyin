import CoreGraphics
import MyDouyinKit
import SwiftUI
#if canImport(UIKit)
import UIKit
#endif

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

/// Reusable async loading / error / empty state presentation used across browse, home, store, and search views.
enum AsyncLoadState: Equatable {
    case loading(String)
    case error(title: String = "加载失败", message: String, retryTitle: String = "重试")
    case empty(title: String, systemImage: String, description: String)
}

struct AsyncLoadStateView<Actions: View>: View {
    let state: AsyncLoadState
    var topPadding: CGFloat = 60
    var onRetry: (() -> Void)? = nil
    @ViewBuilder var extraActions: () -> Actions

    var body: some View {
        switch state {
        case .loading(let message):
            VStack(spacing: 12) {
                ProgressView()
                Text(message)
                    .font(.subheadline)
                    .foregroundStyle(.secondary)
            }
            .frame(maxWidth: .infinity)
            .padding(.top, topPadding)

        case .error(let title, let message, let retryTitle):
            ContentUnavailableView {
                Label(title, systemImage: "exclamationmark.circle")
            } description: {
                Text(message)
            } actions: {
                if let onRetry {
                    Button(action: onRetry) {
                        Text(retryTitle)
                            .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                            .contentShape(Rectangle())
                    }
                    .buttonStyle(.borderedProminent)
                }
                extraActions()
            }

        case .empty(let title, let systemImage, let description):
            ContentUnavailableView {
                Label(title, systemImage: systemImage)
            } description: {
                Text(description)
            } actions: {
                extraActions()
            }
            .padding(.top, topPadding)
        }
    }
}

extension AsyncLoadStateView where Actions == EmptyView {
    init(_ state: AsyncLoadState, topPadding: CGFloat = 60, onRetry: (() -> Void)? = nil) {
        self.state = state
        self.topPadding = topPadding
        self.onRetry = onRetry
        self.extraActions = { EmptyView() }
    }
}

/// Reusable pagination footer combining an in-flight spinner and an error retry control.
struct PaginationFooterView: View {
    let isLoading: Bool
    var loadingMessage: String? = nil
    var loadingAccessibilityLabel: String? = nil
    var errorMessage: String? = nil
    var retryTitle: String = "重试加载"
    var onRetry: (() -> Void)? = nil
    var onLoadingAppear: (() -> Void)? = nil

    var body: some View {
        if isLoading || errorMessage != nil {
            HStack(spacing: 12) {
                Spacer()
                if isLoading {
                    ProgressView()
                        .accessibilityLabel(loadingAccessibilityLabel ?? loadingMessage ?? "正在加载")
                        .onAppear { onLoadingAppear?() }
                    if let loadingMessage, !loadingMessage.isEmpty {
                        Text(loadingMessage)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                    }
                } else if let errorMessage {
                    if !errorMessage.isEmpty {
                        Text(errorMessage)
                            .font(.footnote)
                            .foregroundStyle(.secondary)
                            .lineLimit(1)
                    }
                    if let onRetry {
                        Button(action: onRetry) {
                            Text(retryTitle)
                                .frame(minWidth: PlatformMetrics.minTouchTarget, minHeight: PlatformMetrics.minTouchTarget)
                                .contentShape(Rectangle())
                        }
                        .buttonStyle(.bordered)
                        .clipShape(Capsule())
                    }
                }
                Spacer()
            }
            .padding(.vertical, 12)
        }
    }
}

/// Reusable adaptive `LazyVGrid` of `CoreMediaCard` items with optional `scrollTargetLayout`
/// and bottom `PageBoundary` pagination trigger.
struct PagedMediaGrid<ItemView: View>: View {
    let items: [CoreMediaCard]
    let columns: [GridItem]
    var alignment: HorizontalAlignment = .center
    var spacing: CGFloat = 20
    var isScrollTargetLayout: Bool = false
    var hasBoundary: Bool = true
    var boundaryID: AnyHashable? = nil
    var boundaryHeight: CGFloat = 160
    var onReachBoundary: (@MainActor () async -> Void)? = nil
    @ViewBuilder let itemView: (CoreMediaCard) -> ItemView

    var body: some View {
        LazyVGrid(columns: columns, alignment: alignment, spacing: spacing) {
            ForEach(items, id: \.stableKey) { card in
                itemView(card)
                    .id(card.stableKey)
            }
        }
        .scrollTargetLayout(isEnabled: isScrollTargetLayout)
        .overlay(alignment: .bottom) {
            if hasBoundary, let onReachBoundary {
                PageBoundary(load: onReachBoundary)
                    .frame(height: boundaryHeight)
                    .id(boundaryID ?? AnyHashable(items.count))
            }
        }
    }
}

/// Downsampled cover image backed by `ImagePipeline` so GPU textures match display size.
public struct AsyncCoverImage: View {
    @Environment(AppStore.self) private var store: AppStore?

    public let url: String
    public let source: String
    public var maxPixels: Int = 520
    public var alignment: Alignment = .top
    public var onImageLoaded: ((CGImage) -> Void)?

    private let mediaID: String
    private let previous: String
    @State private var image: CGImage?
    @State private var loadedID = ""
    @State private var failedTaskKey = ""

    public init(
        url: String,
        source: String,
        mediaID: String = "",
        previous: String = "",
        maxPixels: Int = 520,
        alignment: Alignment = .top,
        onImageLoaded: ((CGImage) -> Void)? = nil
    ) {
        self.mediaID = mediaID
        self.previous = previous
        self.url = url
        self.source = source
        self.maxPixels = maxPixels
        self.alignment = alignment
        self.onImageLoaded = onImageLoaded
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
        let taskKey = "\(source)|\(mediaID)|\(maxPixels)|\(url)|\(previous)"
        let rendered: CGImage? = {
            if identity == loadedID, let image { return image }
            if failedTaskKey == taskKey { return nil }
            return ImagePipeline.shared.memoryCover(rawURL: url, source: source, maxPixels: maxPixels)
        }()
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
            .onDisappear {
                image = nil
                loadedID = ""
                failedTaskKey = ""
            }
            .onChange(of: store?.memoryPurgeGeneration ?? 0) { _, _ in
                image = nil
                loadedID = ""
                failedTaskKey = ""
            }
            .task(id: taskKey) {
                let cached = ImagePipeline.shared.memoryCover(rawURL: url, source: source, maxPixels: maxPixels)
                if identity != loadedID {
                    image = cached
                    loadedID = identity
                } else if let cached, image !== cached {
                    image = cached
                }
                if let cached {
                    failedTaskKey = ""
                    onImageLoaded?(cached)
                    return
                }
                let result = await ImagePipeline.shared.loadCover(rawURL: url, source: source, mediaID: mediaID,
                                                                  previous: previous, maxPixels: maxPixels, allowSnapshotRepair: true)
                guard !Task.isCancelled else { return }
                if let result {
                    failedTaskKey = ""
                    if image !== result { image = result }
                    loadedID = identity
                    onImageLoaded?(result)
                } else {
                    failedTaskKey = taskKey
                }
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
    @Environment(\.colorSchemeContrast) private var contrast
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

    private var accessibilitySummary: String {
        var parts: [String] = [card.title]
        if showModeBadge, let mode = card.appleMode {
            parts.append(mode.displayName)
        }
        let author = card.author.trimmingCharacters(in: .whitespacesAndNewlines)
        if !author.isEmpty {
            parts.append(author)
        }
        let subtitle = card.subtitle.trimmingCharacters(in: .whitespacesAndNewlines)
        if !subtitle.isEmpty && subtitle != author {
            parts.append(subtitle)
        }
        if !card.badge.isEmpty {
            parts.append(card.badge)
        } else if card.durationSec > 0 {
            parts.append("时长 \(MediaFormatting.spokenDuration(card.durationSec))")
        }
        if card.progressFraction > 0.01 {
            let pct = Int(round(min(1.0, card.progressFraction) * 100))
            let verb = card.appleMode == .fanqie ? "已读" : (card.appleMode == .ximalaya ? "已听" : "已播放")
            parts.append("\(verb) \(pct)%")
        }
        return parts.joined(separator: "，")
    }

    public var body: some View {
        Button(action: onSelect) {
            VStack(alignment: .leading, spacing: 8) {
                AsyncCoverImage(
                    url: card.cover,
                    source: card.source,
                    mediaID: card.id,
                    maxPixels: ratio >= 1.3 ? 640 : 520,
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
                        .strokeBorder(
                            Color.primary.opacity(
                                contrast == .increased
                                    ? (isHovering ? 0.65 : 0.42)
                                    : (isHovering ? 0.28 : 0.08)
                            ),
                            lineWidth: (contrast == .increased || isHovering) ? 1.0 : 0.5
                        )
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
        .accessibilityElement(children: .ignore)
        .accessibilityLabel(accessibilitySummary)
        .accessibilityAddTraits(.isButton)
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
    @Environment(\.colorSchemeContrast) private var contrast

    public init(message: String?) {
        self.message = message
    }

    public var body: some View {
        Group {
            if let message, !message.isEmpty {
                Text(message)
                    .font(.subheadline.weight(.medium))
                    .foregroundStyle(.primary)
                    .padding(.horizontal, 16)
                    .padding(.vertical, 10)
                    .adaptiveChrome(.regularMaterial, in: Capsule())
                    .overlay(
                        Capsule().strokeBorder(
                            contrast == .increased ? Color.primary.opacity(0.42) : Color.appHairline,
                            lineWidth: contrast == .increased ? 1.0 : 0.5
                        )
                    )
                    .shadow(color: .black.opacity(0.14), radius: 12, y: 4)
                    .padding(.bottom, 20)
                    .transition(reduceMotion ? .opacity : .move(edge: .bottom).combined(with: .opacity))
            }
        }
        .onChange(of: message, initial: true) { _, newMessage in
            guard let newMessage, !newMessage.isEmpty else { return }
            AccessibilityNotification.Announcement(newMessage).post()
        }
    }
}

/// Wrapping horizontal layout for secondary action pills on narrow widths or accessibility text sizes.
public struct WrappingActionLayout: Layout {
    public var horizontalSpacing: CGFloat
    public var verticalSpacing: CGFloat

    public init(horizontalSpacing: CGFloat = 10, verticalSpacing: CGFloat = 8) {
        self.horizontalSpacing = horizontalSpacing
        self.verticalSpacing = verticalSpacing
    }

    public func sizeThatFits(proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) -> CGSize {
        let maxWidth = proposal.width ?? .infinity
        var x: CGFloat = 0
        var y: CGFloat = 0
        var rowHeight: CGFloat = 0
        var totalWidth: CGFloat = 0

        for subview in subviews {
            let ideal = subview.sizeThatFits(.unspecified)
            let size: CGSize
            if maxWidth.isFinite && ideal.width > maxWidth {
                // Re-measure constrained to available width so multi-line AX buttons never clip vertically.
                size = subview.sizeThatFits(ProposedViewSize(width: maxWidth, height: nil))
            } else {
                size = ideal
            }
            if x > 0 && x + size.width > maxWidth {
                x = 0
                y += rowHeight + verticalSpacing
                rowHeight = 0
            }
            totalWidth = max(totalWidth, x + size.width)
            rowHeight = max(rowHeight, size.height)
            x += size.width + horizontalSpacing
        }
        return CGSize(width: min(maxWidth, totalWidth), height: y + rowHeight)
    }

    public func placeSubviews(in bounds: CGRect, proposal: ProposedViewSize, subviews: Subviews, cache: inout ()) {
        var x = bounds.minX
        var y = bounds.minY
        var rowHeight: CGFloat = 0

        for subview in subviews {
            let ideal = subview.sizeThatFits(.unspecified)
            let size: CGSize
            if ideal.width > bounds.width {
                size = subview.sizeThatFits(ProposedViewSize(width: bounds.width, height: nil))
            } else {
                size = ideal
            }
            if x > bounds.minX && x + size.width > bounds.maxX {
                x = bounds.minX
                y += rowHeight + verticalSpacing
                rowHeight = 0
            }
            let clampedWidth = min(size.width, bounds.width)
            subview.place(
                at: CGPoint(x: x, y: y),
                anchor: .topLeading,
                proposal: ProposedViewSize(width: clampedWidth, height: size.height)
            )
            rowHeight = max(rowHeight, size.height)
            x += clampedWidth + horizontalSpacing
        }
    }
}

public struct StoreToastHost: View {
    @Environment(AppStore.self) private var store
    public var bottomInset: CGFloat

    public init(bottomInset: CGFloat = 0) {
        self.bottomInset = bottomInset
    }

    public var body: some View {
        ToastOverlay(message: store.toastMessage)
            .padding(.bottom, bottomInset)
            .allowsHitTesting(false)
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

    func storeToastHost(bottomInset: CGFloat = 0) -> some View {
        overlay(alignment: .bottom) {
            StoreToastHost(bottomInset: bottomInset)
        }
    }
}
