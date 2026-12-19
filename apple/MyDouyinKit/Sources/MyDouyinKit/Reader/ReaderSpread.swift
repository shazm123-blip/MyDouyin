import Foundation

public extension ReaderColumnMode {
    func isDual(width: CGFloat) -> Bool {
        switch self {
        case .single: false
        case .dual: width >= 620
        case .automatic: width >= 820
        }
    }
}

/// The anchor can be on either page. Drawing and navigation always start at
/// the left page, while a narrower layout can still recover the actual anchor.
public struct ReaderSpread: Sendable, Equatable {
    public enum Destination: Sendable, Equatable {
        case page(Int)
        case previousChapter
        case nextChapter
    }

    public let indices: Range<Int>
    private let pageCount: Int
    private let step: Int

    public init(pageIndex: Int, pageCount: Int, dualColumn: Bool) {
        self.pageCount = max(0, pageCount)
        step = dualColumn ? 2 : 1
        let index = max(0, min(pageIndex, self.pageCount - 1))
        let start = index - index % step
        indices = start..<(start + min(step, self.pageCount - start))
    }

    public func turn(forward: Bool) -> Destination {
        if forward {
            return indices.upperBound < pageCount ? .page(indices.upperBound) : .nextChapter
        }
        return indices.lowerBound >= step ? .page(indices.lowerBound - step) : .previousChapter
    }

    public var pageNumbers: String {
        let first = indices.lowerBound + 1
        return indices.count == 2 ? "\(first)–\(indices.upperBound)" : "\(first)"
    }

    public func autoReadSeconds(pages: [ReaderPageSlice], charactersPerMinute: Int) -> Double {
        let count = indices.clamped(to: pages.indices).reduce(0) { $0 + pages[$1].text.count }
        return max(3, Double(max(80, count)) * 60 / Double(max(150, charactersPerMinute)))
    }
}

public extension ReaderPageSlice {
    /// Preserve a split paragraph across a change in column width. Use the
    /// middle of the UTF-16 unit so pageIndex's truncation doesn't round back.
    var readingAnchor: (paragraph: Int, progress: Double) {
        guard let span = paragraphSpans.first else { return (firstParagraphIndex, 0) }
        let offset = span.offsetInParagraph
        let progress = offset > 0 ? (Double(offset) + 0.5) / Double(max(1, span.totalParagraphLength - 1)) : 0
        return (span.paragraphIndex, min(1, progress))
    }
}

/// Keep the original text location through consecutive reflows. A newly
/// laid-out page can start much earlier than the paragraph we were reading.
public struct ReaderPagePosition: Sendable {
    public var index = 0 {
        didSet { anchor = nil }
    }
    public private(set) var anchor: (paragraph: Int, progress: Double)?

    public init() {}

    public mutating func reflow(
        from current: (paragraph: Int, progress: Double),
        resolve: (Int, Double) -> Int
    ) {
        let original = anchor ?? current
        index = resolve(original.paragraph, original.progress)
        anchor = original
    }
}
