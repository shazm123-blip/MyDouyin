import CoreGraphics
import MyDouyinKit
import SwiftUI

/// Downsampled cover image backed by `ImagePipeline` so GPU textures match display size.
public struct AsyncCoverImage: View {
    public let url: String
    public let source: String
    public var maxPixels: Int = 520
    public var alignment: Alignment = .top

    @State private var image: CGImage?

    public init(url: String, source: String, maxPixels: Int = 520, alignment: Alignment = .top) {
        self.url = url
        self.source = source
        self.maxPixels = maxPixels
        self.alignment = alignment
    }

    public var body: some View {
        ZStack {
            Color.appSurfaceControl
            if let image {
                Image(decorative: image, scale: 1.0)
                    .resizable()
                    .scaledToFill()
                    .frame(maxWidth: .infinity, maxHeight: .infinity, alignment: alignment)
            } else {
                Image(systemName: AppleMode(rawValue: source)?.sfSymbol ?? "film")
                    .font(.title3)
                    .foregroundStyle(.tertiary)
                    .accessibilityHidden(true)
            }
        }
        .clipped()
        .task(id: "\(source)|\(maxPixels)|\(url)") {
            guard !url.isEmpty else {
                image = nil
                return
            }
            image = await ImagePipeline.shared.loadImage(rawURL: url, source: source, maxPixelDimension: maxPixels)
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
                    Label("从继续观看移除", systemImage: "trash")
                }
            }
        }
    }
}

public struct ToastOverlay: View {
    public let message: String?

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
                .background(.regularMaterial, in: Capsule())
                .overlay(Capsule().strokeBorder(Color.appHairline, lineWidth: 0.5))
                .shadow(color: .black.opacity(0.14), radius: 12, y: 4)
                .padding(.bottom, 20)
                .transition(.move(edge: .bottom).combined(with: .opacity))
        }
    }
}
