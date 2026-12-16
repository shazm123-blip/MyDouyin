import CoreGraphics
import CoreText
import Foundation

public struct ReaderPageSlice: Sendable, Hashable, Identifiable {
    public let id: Int
    public let text: String
    public let firstParagraphIndex: Int
    public let paragraphIndices: [Int]

    public init(id: Int, text: String, firstParagraphIndex: Int, paragraphIndices: [Int]) {
        self.id = id
        self.text = text
        self.firstParagraphIndex = firstParagraphIndex
        self.paragraphIndices = paragraphIndices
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
            let sliceText = nsFull.substring(with: nsRange).trimmingCharacters(in: .newlines)
            while paraCursor < paragraphRanges.count {
                let r = paragraphRanges[paraCursor].range
                if r.location + r.length <= visible.location {
                    paraCursor += 1
                } else {
                    break
                }
            }
            var hitIndices: [Int] = []
            var scan = paraCursor
            while scan < paragraphRanges.count {
                let entry = paragraphRanges[scan]
                if entry.range.location >= pageEnd { break }
                if NSIntersectionRange(entry.range, nsRange).length > 0 {
                    hitIndices.append(entry.index)
                }
                scan += 1
            }
            pages.append(ReaderPageSlice(
                id: pages.count,
                text: sliceText,
                firstParagraphIndex: hitIndices.first ?? 0,
                paragraphIndices: hitIndices
            ))
            cursor += visible.length
        }

        return pages
    }
}
