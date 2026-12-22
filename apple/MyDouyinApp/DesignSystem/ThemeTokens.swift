import MyDouyinKit
import SwiftUI
#if canImport(AppKit)
import AppKit
#endif
#if canImport(UIKit)
import UIKit
#endif

public extension Color {
    init(hex: UInt32, alpha: Double = 1.0) {
        let r = Double((hex >> 16) & 0xFF) / 255.0
        let g = Double((hex >> 8) & 0xFF) / 255.0
        let b = Double(hex & 0xFF) / 255.0
        self.init(.sRGB, red: r, green: g, blue: b, opacity: alpha)
    }

    static var appCanvasPrimary: Color {
        #if os(macOS)
        Color(nsColor: .windowBackgroundColor)
        #else
        Color(uiColor: .systemBackground)
        #endif
    }

    static var appCanvasGrouped: Color {
        #if os(macOS)
        Color(nsColor: .underPageBackgroundColor)
        #else
        Color(uiColor: .systemGroupedBackground)
        #endif
    }

    static var appSurfaceCard: Color {
        #if os(macOS)
        Color(nsColor: .controlBackgroundColor)
        #else
        Color(uiColor: .secondarySystemGroupedBackground)
        #endif
    }

    static var appSurfaceControl: Color {
        #if os(macOS)
        Color.primary.opacity(0.08)
        #else
        Color(uiColor: .tertiarySystemFill)
        #endif
    }

    static var appHairline: Color {
        #if os(macOS)
        Color(nsColor: .separatorColor)
        #else
        Color(uiColor: .separator)
        #endif
    }

    static let theaterCanvas = Color.black
    /// Deep midnight-slate echoing the MyMedia cobalt glass icon without tinting video content.
    static let theaterSidePane = Color(hex: 0x0B101B)
    /// Opaque fallback surface for floating dark video HUD chrome when Reduce Transparency is enabled.
    static let theaterChromeOpaque = Color(hex: 0x16181E)
    static let theaterInkPrimary = Color(hex: 0xF5F5F7)
    static let theaterInkSecondary = Color(hex: 0xAEAEB2)
    static let badgeHdrGold = Color(hex: 0xF5B742)
    /// Luminous cyan-azure drawn from the MyMedia glass icon rim (11.9:1 on pure black).
    static let badgeTechBlue = Color(hex: 0x38D4F5)

    /// WCAG AA (>= 6.2:1) MyMedia brand cobalt-cyan pill fill independent of macOS user system accent.
    static func brandAccent(for scheme: ColorScheme) -> Color {
        scheme == .dark ? Color(hex: 0x38BDF8) : Color(hex: 0x005EC4)
    }

    static func brandOnAccent(for scheme: ColorScheme) -> Color {
        scheme == .dark ? Color(hex: 0x061322) : Color.white
    }

    /// The bundled opaque accent swatches reach at least 5.55:1 with this foreground.
    static func accentPillForeground(for scheme: ColorScheme) -> Color {
        scheme == .dark ? Color(hex: 0x121214) : Color.white
    }

    /// WCAG AA (>= 5.8:1) warm rating/score highlight safe on both white/grouped light cards and dark surfaces.
    static func semanticScore(for scheme: ColorScheme, highContrast: Bool = false) -> Color {
        if highContrast {
            return scheme == .dark ? Color(hex: 0xFFD060) : Color(hex: 0x7A3400)
        }
        return scheme == .dark ? Color(hex: 0xF5B742) : Color(hex: 0x9A4D00)
    }

    /// WCAG AA (>= 6.3:1) semantic success ink for signed-in and completed status labels across Light & Dark modes.
    static func semanticSuccess(for scheme: ColorScheme, highContrast: Bool = false) -> Color {
        if highContrast {
            return scheme == .dark ? Color(hex: 0x5CE67A) : Color(hex: 0x0E5220)
        }
        return scheme == .dark ? Color(hex: 0x30D158) : Color(hex: 0x166E2E)
    }

    /// WCAG AA (>= 6.5:1) semantic warning/timer ink safe on Light & Dark surfaces.
    static func semanticWarning(for scheme: ColorScheme, highContrast: Bool = false) -> Color {
        if highContrast {
            return scheme == .dark ? Color(hex: 0xFFC44D) : Color(hex: 0x7A3400)
        }
        return scheme == .dark ? Color(hex: 0xFFB020) : Color(hex: 0x9E4600)
    }

    /// WCAG AA (>= 4.75:1 even on 16%-tinted #2C2C2E dark surfaces and >= 5.0:1 on Light #FFFFFF/#F2F2F7) semantic error ink.
    static func semanticError(for scheme: ColorScheme, highContrast: Bool = false) -> Color {
        if highContrast {
            return scheme == .dark ? Color(hex: 0xFFB3AE) : Color(hex: 0x9E0F09)
        }
        return scheme == .dark ? Color(hex: 0xFF8A80) : Color(hex: 0xC41E15)
    }
}

public extension AppleMode {
    func accentColor(for scheme: ColorScheme) -> Color {
        Color(hex: scheme == .dark ? darkAccentHex : lightAccentHex)
    }

    func onAccentColor(for scheme: ColorScheme) -> Color {
        Color(hex: onAccentHex(isDark: scheme == .dark))
    }
}

public extension ReaderPaperTheme {
    var backgroundColor: Color { Color(hex: backgroundHex) }
    var textColor: Color { Color(hex: textHex) }
    var secondaryColor: Color { Color(hex: secondaryHex) }
    var ttsAccentColor: Color { Color(hex: ttsAccentHex) }
}

public enum MediaFormatting {
    public static func duration(_ totalSeconds: Int) -> String {
        let clamped = max(0, totalSeconds)
        let h = clamped / 3600
        let m = (clamped % 3600) / 60
        let s = clamped % 60
        if h > 0 {
            return String(format: "%d:%02d:%02d", h, m, s)
        }
        return String(format: "%02d:%02d", m, s)
    }

    public static func spokenDuration(_ totalSeconds: Int) -> String {
        let clamped = max(0, totalSeconds)
        let h = clamped / 3600
        let m = (clamped % 3600) / 60
        let s = clamped % 60
        if h > 0 {
            return m > 0 ? "\(h) 小时 \(m) 分" : "\(h) 小时"
        }
        if m > 0 {
            return s > 0 ? "\(m) 分 \(s) 秒" : "\(m) 分钟"
        }
        return "\(s) 秒"
    }

    public static func byteCount(_ bytes: Int64) -> String {
        guard bytes > 0 else { return "0 KB" }
        return ByteCountFormatter.string(fromByteCount: bytes, countStyle: .file)
    }
}

public enum PlatformMetrics {
    #if os(iOS)
    public static let minTouchTarget: CGFloat = 44
    public static let minPillHeight: CGFloat = 44
    #else
    public static let minTouchTarget: CGFloat = 28
    public static let minPillHeight: CGFloat = 34
    #endif
}

private struct AdaptiveChromeShapeModifier<S: InsettableShape>: ViewModifier {
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var contrast
    let material: Material
    let opaqueColor: Color
    let shape: S

    func body(content: Content) -> some View {
        let highContrast = contrast == .increased
        let base = Group {
            if reduceTransparency || highContrast {
                content.background(opaqueColor, in: shape)
            } else {
                content.background(material, in: shape)
            }
        }
        if highContrast {
            base.overlay(shape.strokeBorder(Color.primary.opacity(0.42), lineWidth: 1.0))
        } else {
            base
        }
    }
}

private struct AdaptiveChromeFillModifier: ViewModifier {
    @Environment(\.accessibilityReduceTransparency) private var reduceTransparency
    @Environment(\.colorSchemeContrast) private var contrast
    let material: Material
    let opaqueColor: Color

    func body(content: Content) -> some View {
        if reduceTransparency || contrast == .increased {
            content.background(opaqueColor)
        } else {
            content.background(material)
        }
    }
}

public extension View {
    func adaptiveChrome<S: InsettableShape>(
        _ material: Material,
        opaque: Color = .appSurfaceCard,
        in shape: S
    ) -> some View {
        modifier(AdaptiveChromeShapeModifier(material: material, opaqueColor: opaque, shape: shape))
    }

    func adaptiveChrome(
        _ material: Material,
        opaque: Color = .appSurfaceCard
    ) -> some View {
        modifier(AdaptiveChromeFillModifier(material: material, opaqueColor: opaque))
    }

    /// High-contrast dark backing for floating overlays over arbitrary bright video frames (>= 7:1 even over white HDR).
    func adaptiveVideoOverlayChrome<S: InsettableShape>(in shape: S) -> some View {
        self
            .background(Color.theaterChromeOpaque.opacity(0.84), in: shape)
            .overlay(shape.strokeBorder(Color.white.opacity(0.16), lineWidth: 0.75))
            .environment(\.colorScheme, .dark)
    }

    #if os(macOS)
    /// Adds pointer hover and press feedback for custom `.plain` desktop controls (`buttons.md › Desktop`).
    func macHoverFeedback(cornerRadius: CGFloat = 10) -> some View {
        modifier(MacHoverFeedbackModifier(cornerRadius: cornerRadius))
    }
    #endif
}

#if os(macOS)
private struct MacHoverFeedbackModifier: ViewModifier {
    let cornerRadius: CGFloat
    @State private var isHovered = false

    func body(content: Content) -> some View {
        content
            .background(
                RoundedRectangle(cornerRadius: cornerRadius, style: .continuous)
                    .fill(isHovered ? Color.primary.opacity(0.06) : Color.clear)
            )
            .onHover { hovering in
                isHovered = hovering
            }
    }
}

public extension Notification.Name {
    static let macToggleVideoFullscreen = Notification.Name("MyDouyin.macToggleVideoFullscreen")
    static let macToggleVideoFloating = Notification.Name("MyDouyin.macToggleVideoFloating")
    static let macRefreshActiveView = Notification.Name("MyDouyin.macRefreshActiveView")
}
#endif
