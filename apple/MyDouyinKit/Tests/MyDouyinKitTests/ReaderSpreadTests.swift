import Foundation
import Testing
@testable import MyDouyinKit

struct ReaderSpreadTests {
    private func spread(_ index: Int, count: Int = 6, dual: Bool = true) -> ReaderSpread {
        ReaderSpread(pageIndex: index, pageCount: count, dualColumn: dual)
    }

    @Test func turnsByWholeSpreadsFromEitherPage() {
        #expect(spread(0).indices == 0..<2)
        #expect(spread(0).pageNumbers == "1–2")
        #expect(spread(3).pageNumbers == "3–4")
        #expect(spread(4, count: 5).pageNumbers == "5")
        #expect(spread(0).turn(forward: true) == .page(2))
        #expect(spread(2).indices == 2..<4)
        #expect(spread(2).turn(forward: false) == .page(0))
        // A bookmark or a spoken paragraph may resolve to the right-hand page.
        #expect(spread(3).indices == 2..<4)
        #expect(spread(3).turn(forward: true) == .page(4))
        #expect(spread(3).turn(forward: false) == .page(0))
    }

    @Test(arguments: [1, 2, 3, 4, 5, 6, 99, 100])
    func chapterBoundariesAndReturnToLastSpread(count: Int) {
        let first = spread(0, count: count)
        let last = spread(count - 1, count: count)
        #expect(first.turn(forward: false) == .previousChapter)
        #expect(last.turn(forward: true) == .nextChapter)
        #expect(last.indices == (count - (count.isMultiple(of: 2) ? 2 : 1))..<count)
        var forward: [Int] = []
        var backward: [Int] = []
        var current = first
        for _ in 0..<count {
            forward.append(contentsOf: current.indices)
            guard case .page(let index) = current.turn(forward: true) else { break }
            current = spread(index, count: count)
        }
        for _ in 0..<count {
            backward.append(contentsOf: current.indices.reversed())
            guard case .page(let index) = current.turn(forward: false) else { break }
            current = spread(index, count: count)
        }
        #expect(forward == Array(0..<count))
        #expect(backward == Array((0..<count).reversed()))
    }

    @Test func narrowWindowsTurnOnePageAndKeepTheAnchor() {
        #expect(!ReaderColumnMode.single.isDual(width: 1200))
        #expect(!ReaderColumnMode.automatic.isDual(width: 819))
        #expect(ReaderColumnMode.automatic.isDual(width: 820))
        #expect(ReaderColumnMode.dual.isDual(width: 620))
        let narrow = spread(3, dual: ReaderColumnMode.dual.isDual(width: 619))
        #expect(narrow.indices == 3..<4)
        #expect(narrow.turn(forward: false) == .page(2))
        #expect(narrow.turn(forward: true) == .page(4))
        #expect(spread(narrow.indices.lowerBound).indices == 2..<4)
    }

    @Test func emptyAndOutOfRangePagesStaySafe() {
        #expect(spread(2, count: 0).indices.isEmpty)
        #expect(spread(-1).indices == 0..<2)
        #expect(spread(123).indices == 4..<6)
        #expect(spread(123, count: 5).indices == 4..<5)
    }

    @Test func autoReadTimesBothColumnsAndOnlyTheRealLastPage() {
        let pages = [200, 300, 100].enumerated().map { index, count in
            ReaderPageSlice(id: index, text: String(repeating: "文", count: count),
                            firstParagraphIndex: index, paragraphIndices: [index])
        }
        #expect(spread(0, count: 3).autoReadSeconds(pages: pages, charactersPerMinute: 300) == 100)
        #expect(spread(2, count: 3).autoReadSeconds(pages: pages, charactersPerMinute: 300) == 20)
        #expect(spread(0, count: 3, dual: false).autoReadSeconds(pages: pages, charactersPerMinute: 300) == 40)
    }

    @Test func narrowingWindowPreservesOffsetInsideLongParagraph() throws {
        let paragraphs = [String(repeating: "长段落跨越多页。", count: 500)]
        func paginate(_ width: CGFloat) -> [ReaderPageSlice] {
            CoreTextPaginator.paginate(chapterTitle: "章节", paragraphs: paragraphs,
                pageSize: CGSize(width: width, height: 320), fontSize: 20,
                lineSpacingMultiplier: 1.4, paragraphSpacing: 8)
        }
        let wide = paginate(340)
        try #require(wide.count > 6)
        let anchor = wide[4].readingAnchor
        #expect(anchor.progress > 0)
        let narrow = paginate(460)
        let index = CoreTextPaginator.pageIndex(in: narrow, forParagraph: anchor.paragraph, progress: anchor.progress)
        let oldOffset = try #require(wide[4].paragraphSpans.first).offsetInParagraph
        let newSpan = try #require(narrow[index].paragraphSpans.first)
        #expect(newSpan.offsetInParagraph <= oldOffset)
        #expect(newSpan.offsetInParagraph + newSpan.utf16Length > oldOffset)
    }

    @Test func repeatedResizeKeepsTheOriginalTextUntilANavigation() {
        var position = ReaderPagePosition()
        position.index = 2
        // Page 3 starts at paragraph 16. After narrowing, it falls in the
        // middle of page 2, whose first paragraph is 10.
        position.reflow(from: (16, 0.25)) { paragraph, _ in paragraph / 10 }
        #expect(position.index == 1)
        position.reflow(from: (10, 0)) { paragraph, progress in
            #expect(progress == 0.25)
            return paragraph / 8
        }
        #expect(spread(position.index).indices == 2..<4)
        position.index = 4
        position.reflow(from: (32, 0)) { paragraph, _ in paragraph / 10 }
        #expect(position.index == 3)
    }
}
