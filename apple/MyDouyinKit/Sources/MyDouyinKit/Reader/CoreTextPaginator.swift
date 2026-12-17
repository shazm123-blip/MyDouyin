import CoreGraphics
import CoreText
import Foundation

public struct ReaderParagraphSpan: Sendable, Hashable {
    public let paragraphIndex: Int
    public let utf16Location: Int
    public let utf16Length: Int
    public let offsetInParagraph: Int
    public let totalParagraphLength: Int

    public init(
        paragraphIndex: Int,
        utf16Location: Int,
        utf16Length: Int,
        offsetInParagraph: Int,
        totalParagraphLength: Int
    ) {
        self.paragraphIndex = paragraphIndex
        self.utf16Location = utf16Location
        self.utf16Length = utf16Length
        self.offsetInParagraph = offsetInParagraph
        self.totalParagraphLength = totalParagraphLength
    }
}

public struct ReaderPageSlice: Sendable, Hashable, Identifiable {
    public let id: Int
    public let text: String
    public let firstParagraphIndex: Int
    public let paragraphIndices: [Int]
    public let paragraphSpans: [ReaderParagraphSpan]

    public init(
        id: Int,
        text: String,
        firstParagraphIndex: Int,
        paragraphIndices: [Int],
        paragraphSpans: [ReaderParagraphSpan] = []
    ) {
        self.id = id
        self.text = text
        self.firstParagraphIndex = firstParagraphIndex
        self.paragraphIndices = paragraphIndices
        self.paragraphSpans = paragraphSpans
    }
}

/// Pure CoreText chapter paginator that breaks paragraphs into screen-sized pages
/// once per layout change (font size / line spacing / container size), enabling
/// zero-frame-rate idle reading on ProMotion LTPO displays.
public enum CoreTextPaginator {
    public static func paginate(
        chapterTitle: String,
        paragraphs: [String],
        pageSize: CGSize,
        fontSize: Double,
        lineSpacingMultiplier: Double,
        paragraphSpacing: Double
    ) -> [ReaderPageSlice] {
        guard pageSize.width >= 80, pageSize.height >= 120 else {
            return paragraphs.isEmpty ? [] : [
                ReaderPageSlice(id: 0, text: paragraphs.joined(separator: "\n"), firstParagraphIndex: 0, paragraphIndices: Array(0..<paragraphs.count))
            ]
        }

        // Build full attributed string and track paragraph UTF-16 ranges.
        let fullText = NSMutableAttributedString()
        var paragraphRanges: [(index: Int, range: NSRange)] = []

        let bodyFont = CTFontCreateWithName("PingFangSC-Regular" as CFString, CGFloat(fontSize), nil)
        let titleFont = CTFontCreateWithName("PingFangSC-Semibold" as CFString, CGFloat(fontSize + 4), nil)

        var lineSpacing = CGFloat(fontSize * max(0.2, lineSpacingMultiplier - 1.0))
        var paraSpace = CGFloat(paragraphSpacing)
        var titleParaSpace = CGFloat(paragraphSpacing + 8)

        let bodyStyle = withUnsafePointer(to: &lineSpacing) { lsPtr in
            withUnsafePointer(to: &paraSpace) { psPtr in
                var settings = [
                    CTParagraphStyleSetting(spec: .lineSpacingAdjustment, valueSize: MemoryLayout<CGFloat>.size, value: lsPtr),
                    CTParagraphStyleSetting(spec: .paragraphSpacing, valueSize: MemoryLayout<CGFloat>.size, value: psPtr),
                ]
                return CTParagraphStyleCreate(&settings, settings.count)
            }
        }
        let titleStyle = withUnsafePointer(to: &titleParaSpace) { psPtr in
            var settings = [
                CTParagraphStyleSetting(spec: .paragraphSpacing, valueSize: MemoryLayout<CGFloat>.size, value: psPtr),
            ]
            return CTParagraphStyleCreate(&settings, settings.count)
        }

        if !chapterTitle.isEmpty {
            let titleAttrs: [NSAttributedString.Key: Any] = [
                NSAttributedString.Key(rawValue: kCTFontAttributeName as String): titleFont,
                NSAttributedString.Key(rawValue: kCTParagraphStyleAttributeName as String): titleStyle,
            ]
            fullText.append(NSAttributedString(string: chapterTitle + "\n", attributes: titleAttrs))
        }

        let bodyAttrs: [NSAttributedString.Key: Any] = [
            NSAttributedString.Key(rawValue: kCTFontAttributeName as String): bodyFont,
            NSAttributedString.Key(rawValue: kCTParagraphStyleAttributeName as String): bodyStyle,
        ]
        for (idx, raw) in paragraphs.enumerated() {
            let clean = raw.trimmingCharacters(in: .whitespacesAndNewlines)
            guard !clean.isEmpty else { continue }
            let start = fullText.length
            let line = "　　" + clean + "\n"
            fullText.append(NSAttributedString(string: line, attributes: bodyAttrs))
            paragraphRanges.append((idx, NSRange(location: start, length: fullText.length - start)))
        }

        guard fullText.length > 0 else { return [] }

        let framesetter = CTFramesetterCreateWithAttributedString(fullText)
        let path = CGPath(rect: CGRect(origin: .zero, size: pageSize), transform: nil)
        let nsFull = fullText.string as NSString

        var pages: [ReaderPageSlice] = []
        var cursor = 0
        var paraCursor = 0
        var guardIterations = 0
        while cursor < fullText.length && guardIterations < 2000 {
            guardIterations += 1
            let frame = CTFramesetterCreateFrame(framesetter, CFRange(location: cursor, length: 0), path, nil)
            let visible = CTFrameGetVisibleStringRange(frame)
            guard visible.length > 0 else { break }

            let nsRange = NSRange(location: visible.location, length: visible.length)
            let pageEnd = visible.location + visible.length
            let rawSlice = nsFull.substring(with: nsRange)
            let leadingNewlines = rawSlice.prefix(while: { $0.isNewline })
            let leadingUTF16 = (String(leadingNewlines) as NSString).length
            let sliceText = rawSlice.trimmingCharacters(in: .newlines)
            let sliceUTF16Length = (sliceText as NSString).length
            while paraCursor < paragraphRanges.count {
                let r = paragraphRanges[paraCursor].range
                if r.location + r.length <= visible.location {
                    paraCursor += 1
                } else {
                    break
                }
            }
            var hitIndices: [Int] = []
            var hitSpans: [ReaderParagraphSpan] = []
            var scan = paraCursor
            while scan < paragraphRanges.count {
                let entry = paragraphRanges[scan]
                if entry.range.location >= pageEnd { break }
                let inter = NSIntersectionRange(entry.range, nsRange)
                if inter.length > 0 {
                    hitIndices.append(entry.index)
                    let localStart = max(0, (inter.location - nsRange.location) - leadingUTF16)
                    let localEnd = min(sliceUTF16Length, (inter.location + inter.length - nsRange.location) - leadingUTF16)
                    let localLen = max(0, localEnd - localStart)
                    if localLen > 0 {
                        hitSpans.append(ReaderParagraphSpan(
                            paragraphIndex: entry.index,
                            utf16Location: localStart,
                            utf16Length: localLen,
                            offsetInParagraph: inter.location - entry.range.location,
                            totalParagraphLength: entry.range.length
                        ))
                    }
                }
                scan += 1
            }
            pages.append(ReaderPageSlice(
                id: pages.count,
                text: sliceText,
                firstParagraphIndex: hitIndices.first ?? 0,
                paragraphIndices: hitIndices,
                paragraphSpans: hitSpans
            ))
            cursor += visible.length
        }

        return pages
    }

    /// Resolves the page containing `paragraph` at fractional `progress` (`0.0..<1.0`).
    /// When a long paragraph spans multiple pages, `progress` picks the exact slice.
    public static func pageIndex(
        in pages: [ReaderPageSlice],
        forParagraph paragraph: Int,
        progress: Double = 0
    ) -> Int {
        guard !pages.isEmpty else { return 0 }
        let clampedProgress = min(max(0, progress), 0.9999)

        let spanMatches: [(Int, ReaderParagraphSpan)] = pages.enumerated().compactMap { idx, slice in
            guard let span = slice.paragraphSpans.first(where: { $0.paragraphIndex == paragraph }) else { return nil }
            return (idx, span)
        }
        if !spanMatches.isEmpty {
            if spanMatches.count == 1 { return spanMatches[0].0 }
            let total = max(1, spanMatches[0].1.totalParagraphLength)
            let targetOffset = Int(Double(max(0, total - 1)) * clampedProgress)
            return spanMatches.first(where: { targetOffset < $0.1.offsetInParagraph + $0.1.utf16Length })?.0
                ?? spanMatches.last!.0
        }

        let pageMatches = pages.indices.filter { pages[$0].paragraphIndices.contains(paragraph) }
        if !pageMatches.isEmpty {
            if pageMatches.count == 1 { return pageMatches[0] }
            let slot = min(pageMatches.count - 1, Int(clampedProgress * Double(pageMatches.count)))
            return pageMatches[slot]
        }

        guard paragraph > 0 else { return 0 }
        if let firstAfter = pages.firstIndex(where: { ($0.paragraphIndices.last ?? $0.firstParagraphIndex) >= paragraph }) {
            return firstAfter
        }
        return pages.count - 1
    }
}
