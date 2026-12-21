import CoreGraphics
import Foundation
import ImageIO
import Testing
@testable import MyDouyinKit

private func srgbLuminance(_ hex: UInt32) -> Double {
    func linear(_ c: UInt32) -> Double {
        let v = Double(c) / 255.0
        return v <= 0.04045 ? v / 12.92 : pow((v + 0.055) / 1.055, 2.4)
    }
    let r = linear((hex >> 16) & 0xFF)
    let g = linear((hex >> 8) & 0xFF)
    let b = linear(hex & 0xFF)
    return 0.2126 * r + 0.7152 * g + 0.0722 * b
}

private func blendHex(fg: UInt32, alpha: Double, bg: UInt32) -> UInt32 {
    func ch(_ c: UInt32, _ shift: UInt32) -> Double { Double((c >> shift) & 0xFF) }
    let r = UInt32(round(ch(fg, 16) * alpha + ch(bg, 16) * (1 - alpha)))
    let g = UInt32(round(ch(fg, 8) * alpha + ch(bg, 8) * (1 - alpha)))
    let b = UInt32(round(ch(fg, 0) * alpha + ch(bg, 0) * (1 - alpha)))
    return (r << 16) | (g << 8) | b
}

private func contrastRatio(_ fg: UInt32, _ bg: UInt32) -> Double {
    let l1 = srgbLuminance(fg)
    let l2 = srgbLuminance(bg)
    return (max(l1, l2) + 0.05) / (min(l1, l2) + 0.05)
}

@Test func pixelBucketMatches640WidescreenCardsWithout1024Inflation() {
    #expect(ImagePipeline.pixelBucket(640) == 640)
    #expect(ImagePipeline.pixelBucket(520) == 520)
    #expect(ImagePipeline.pixelBucket(641) == 1024)
}

@Test func modeBadgeAndReaderThemeMeetWCAGAA() {
    for mode in AppleMode.allCases {
        let onWhitePill = blendHex(fg: mode.lightAccentHex, alpha: 0.14, bg: 0xFFFFFF)
        let onGroupedPill = blendHex(fg: mode.lightAccentHex, alpha: 0.14, bg: 0xF2F2F7)
        #expect(contrastRatio(mode.lightAccentHex, onWhitePill) >= 4.5, "\(mode) light pill on white < 4.5")
        #expect(contrastRatio(mode.lightAccentHex, onGroupedPill) >= 4.5, "\(mode) light pill on grouped < 4.5")
        #expect(contrastRatio(mode.onAccentHex(isDark: true), mode.darkAccentHex) >= 4.5, "\(mode) dark filled pill < 4.5")
        #expect(contrastRatio(mode.darkAccentHex, 0x28282A) >= 4.7, "\(mode) dark accent on #28282A < 4.7")
    }
    #expect(contrastRatio(0xFF5A50, 0x28282A) >= 4.7, "semanticError(.dark) on #28282A < 4.7")
    #expect(contrastRatio(0x2E9BFF, 0x28282A) >= 4.7, "AccentColor dark on #28282A < 4.7")

    for theme in ReaderPaperTheme.allCases {
        #expect(contrastRatio(theme.secondaryHex, theme.backgroundHex) >= 4.5, "\(theme) secondary < 4.5")
        #expect(contrastRatio(theme.ttsAccentHex, theme.backgroundHex) >= 4.5, "\(theme) ttsAccent < 4.5")
    }
}

@Test func fanqieAlignmentCachePersistsAcrossRestartsAndClearsMemory() async throws {
    let dir = FileManager.default.temporaryDirectory.appending(path: "align-cache-\(UUID().uuidString)", directoryHint: .isDirectory)
    defer { try? FileManager.default.removeItem(at: dir) }

    let cache1 = FanqieAlignmentCache(directory: dir)
    let sample: [Int: Int64] = [0: 0, 1: 3420, 2: 7850]
    await cache1.set(sample, bookId: "book-1", itemId: "chap-9", toneId: 42)
    await cache1.clearMemory()

    let reloaded = await cache1.get(bookId: "book-1", itemId: "chap-9", toneId: 42)
    #expect(reloaded == sample)

    let cache2 = FanqieAlignmentCache(directory: dir)
    let coldLoaded = await cache2.get(bookId: "book-1", itemId: "chap-9", toneId: 42)
    #expect(coldLoaded == sample)
}
