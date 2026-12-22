#if os(iOS)
import MyDouyinKit
import SwiftUI
import UIKit

/// One layout manager measures and draws the same glyphs, including split paragraphs.
@MainActor
final class BookLayout {
    let storage = NSTextStorage()
    let manager = NSLayoutManager()
    private(set) var pages: [ReaderPageSlice] = []
    private(set) var starts: [Int] = []
    private(set) var paragraphRanges: [NSRange] = []
    private(set) var highlightedParagraph: Int?
    private var previousHighlightedRange: NSRange?
    private(set) var ttsBadge: String?
    private var layoutCursor: Int = 0
    private var layoutParagraph: Int = 0
    private let pageContainerSize: CGSize
    var isLayoutComplete: Bool { layoutCursor >= storage.length }
    let chapterTitle: String
    let safeSize: CGSize
    let safeInsets: EdgeInsets
    let inset: CGFloat
    let footerHorizontalInset: CGFloat
    let paper: UIColor
    let backPaper: UIColor
    let secondaryInk: UIColor
    let ttsInk: UIColor
    let isDark: Bool
    private let footerPageAttrs: [NSAttributedString.Key: Any]
    private let footerBadgeAttrs: [NSAttributedString.Key: Any]
    private let footerTitleAttrs: [NSAttributedString.Key: Any]
    private let footerLineHeight: CGFloat
    private let footerTitleLineHeight: CGFloat

    init(
        chapter: CoreReadChapter,
        bookTitle: String,
        size: CGSize,
        safeAreaInsets: EdgeInsets,
        settings: ReaderSettings,
        theme: ReaderPaperTheme,
        scale: CGFloat,
        initialPageLimit: Int = 6
    ) {
        chapterTitle = chapter.title.isEmpty ? bookTitle : chapter.title
        safeSize = size
        safeInsets = safeAreaInsets
        inset = min(settings.horizontalMargin, size.width / 4)
        footerHorizontalInset = max(20, settings.horizontalMargin)
        paper = UIColor(theme.backgroundColor)
        backPaper = Self.backPaperColor(for: theme)
        secondaryInk = UIColor(theme.secondaryColor)
        ttsInk = UIColor(theme.ttsAccentColor)
        isDark = theme.isDark
        let pageFont = UIFontMetrics(forTextStyle: .caption2)
            .scaledFont(for: UIFont.monospacedDigitSystemFont(ofSize: 12, weight: .regular))
        let titleFont = UIFont.preferredFont(forTextStyle: .caption2)
        let badgeFont = UIFont.systemFont(ofSize: titleFont.pointSize, weight: .medium)
        let titlePara = NSMutableParagraphStyle()
        titlePara.lineBreakMode = .byTruncatingTail
        footerLineHeight = max(pageFont.lineHeight, titleFont.lineHeight)
        footerTitleLineHeight = titleFont.lineHeight
        footerPageAttrs = [.font: pageFont, .foregroundColor: secondaryInk]
        footerBadgeAttrs = [.font: badgeFont, .foregroundColor: ttsInk]
        footerTitleAttrs = [.font: titleFont, .foregroundColor: secondaryInk, .paragraphStyle: titlePara]

        let width = floor(size.width - inset * 2)
        // Reserve top padding (20pt) + scaled footer line height + breathing gap so
        // Accessibility Dynamic Type (AX1–AX5) footers never collide with book prose.
        let height = max(120, floor(size.height - 20 - 20 - max(28, ceil(footerLineHeight))))
        pageContainerSize = CGSize(width: max(60, width), height: height)
        let points = settings.fontSize * scale
        let boldText = UIAccessibility.isBoldTextEnabled
        let base = UIFont.systemFont(ofSize: points, weight: boldText ? .semibold : .regular)
        let font: UIFont
        switch settings.fontFamily {
        case .systemSans:
            font = base
        case .kaiti:
            if let kaiti = UIFont(name: "STKaiti", size: points) {
                if boldText, let boldDesc = kaiti.fontDescriptor.withSymbolicTraits(.traitBold) {
                    font = UIFont(descriptor: boldDesc, size: points)
                } else {
                    font = kaiti
                }
            } else {
                font = base
            }
        case .serif, .rounded:
            let design: UIFontDescriptor.SystemDesign = settings.fontFamily == .serif ? .serif : .rounded
            let desc = base.fontDescriptor.withDesign(design) ?? base.fontDescriptor
            font = UIFont(descriptor: desc, size: points)
        }
        let textColor = UIColor(theme.textColor)
        let titleStyle = NSMutableParagraphStyle()
        titleStyle.lineSpacing = points * max(0, settings.lineSpacingMultiplier - 1)
        titleStyle.paragraphSpacing = settings.paragraphSpacing + 8
        titleStyle.firstLineHeadIndent = 0
        let titleAttrs: [NSAttributedString.Key: Any] = [
            .font: UIFont.systemFont(ofSize: points + 4, weight: boldText ? .bold : .semibold),
            .paragraphStyle: titleStyle,
            .foregroundColor: textColor
        ]
        let bodyStyle = NSMutableParagraphStyle()
        bodyStyle.lineSpacing = points * max(0, settings.lineSpacingMultiplier - 1)
        bodyStyle.paragraphSpacing = settings.paragraphSpacing
        bodyStyle.firstLineHeadIndent = points * 2
        let bodyAttrs: [NSAttributedString.Key: Any] = [
            .font: font,
            .paragraphStyle: bodyStyle,
            .foregroundColor: textColor
        ]
        storage.beginEditing()
        if !chapter.title.isEmpty {
            storage.append(NSAttributedString(string: chapter.title + "\n", attributes: titleAttrs))
        }
        var ranges: [NSRange] = []
        ranges.reserveCapacity(chapter.paragraphs.count)
        for paragraph in chapter.paragraphs {
            let start = storage.length
            let text = paragraph.trimmingCharacters(in: .whitespacesAndNewlines)
            if !text.isEmpty {
                storage.append(NSAttributedString(string: text + "\n", attributes: bodyAttrs))
            }
            ranges.append(NSRange(location: start, length: storage.length - start))
        }
        storage.endEditing()
        paragraphRanges = ranges
        storage.addLayoutManager(manager)
        _ = layoutNextChunk(maxPages: max(1, initialPageLimit))
    }

    /// Lays out up to `maxPages` additional TextKit containers incrementally so long
    /// chapters never stall `@MainActor` on initial open or reflow.
    @discardableResult
    func layoutNextChunk(maxPages: Int = 8) -> Bool {
        guard layoutCursor < storage.length, maxPages > 0 else { return false }
        var added = 0
        while layoutCursor < storage.length && added < maxPages {
            let container = NSTextContainer(size: pageContainerSize)
            container.lineFragmentPadding = 0
            manager.addTextContainer(container)
            let glyphs = manager.glyphRange(for: container)
            let range = manager.characterRange(forGlyphRange: glyphs, actualGlyphRange: nil)
            guard NSMaxRange(range) > layoutCursor else {
                layoutCursor = storage.length
                break
            }
            layoutCursor = NSMaxRange(range)
            while layoutParagraph < paragraphRanges.count && NSMaxRange(paragraphRanges[layoutParagraph]) <= range.location {
                layoutParagraph += 1
            }
            var indices: [Int] = []
            var i = layoutParagraph
            while i < paragraphRanges.count && paragraphRanges[i].location < layoutCursor {
                if paragraphRanges[i].length > 0 { indices.append(i) }
                i += 1
            }
            starts.append(range.location)
            pages.append(.init(id: pages.count, text: storage.attributedSubstring(from: range).string,
                               firstParagraphIndex: indices.first ?? 0, paragraphIndices: indices))
            added += 1
        }
        return added > 0
    }

    func ensureLayoutThrough(pageIndex: Int) {
        while pages.count <= pageIndex && !isLayoutComplete {
            if !layoutNextChunk(maxPages: 8) { break }
        }
    }

    func ensureLayoutThrough(offset: Int) {
        let clamped = min(max(0, offset), storage.length)
        while layoutCursor <= clamped && !isLayoutComplete {
            if !layoutNextChunk(maxPages: 8) { break }
        }
    }

    func ensureLayoutComplete() {
        while !isLayoutComplete {
            if !layoutNextChunk(maxPages: 16) { break }
        }
    }

    private static func backPaperColor(for theme: ReaderPaperTheme) -> UIColor {
        if theme.isDark {
            return UIColor.black.withAlphaComponent(0.84)
        }
        let base = UIColor(theme.backgroundColor)
        var r: CGFloat = 0, g: CGFloat = 0, b: CGFloat = 0, a: CGFloat = 0
        if base.getRed(&r, green: &g, blue: &b, alpha: &a) {
            return UIColor(red: r * 0.94, green: g * 0.94, blue: b * 0.94, alpha: 1.0)
        }
        return base
    }

    @discardableResult
    func highlight(paragraph: Int?, color: UIColor) -> Bool {
        guard highlightedParagraph != paragraph else { return false }
        highlightedParagraph = paragraph
        storage.beginEditing()
        if let prev = previousHighlightedRange,
           prev.length > 0,
           NSMaxRange(prev) <= storage.length {
            storage.removeAttribute(.backgroundColor, range: prev)
        }
        previousHighlightedRange = nil
        if let paragraph, paragraphRanges.indices.contains(paragraph) {
            let range = paragraphRanges[paragraph]
            if range.length > 0, NSMaxRange(range) <= storage.length {
                storage.addAttribute(.backgroundColor, value: color, range: range)
                previousHighlightedRange = range
            }
        }
        storage.endEditing()
        return true
    }

    @discardableResult
    func updateTTSBadge(_ badge: String?) -> Bool {
        guard ttsBadge != badge else { return false }
        ttsBadge = badge
        return true
    }

    func pageIndex(forParagraph paragraph: Int, progress: Double = 0) -> Int {
        if paragraphRanges.indices.contains(paragraph) {
            let range = paragraphRanges[paragraph]
            let clamped = min(max(0, progress), 0.9999)
            let offset = range.location + Int(Double(max(0, range.length - 1)) * clamped)
            ensureLayoutThrough(offset: offset)
            if !starts.isEmpty, range.length > 0 {
                return starts.lastIndex(where: { $0 <= offset }) ?? 0
            }
        } else {
            ensureLayoutComplete()
        }
        guard !starts.isEmpty else { return 0 }
        return CoreTextPaginator.pageIndex(in: pages, forParagraph: paragraph, progress: progress)
    }

    func draw(_ index: Int, in bounds: CGRect) {
        ensureLayoutThrough(pageIndex: index)
        guard manager.textContainers.indices.contains(index) else { return }
        let container = manager.textContainers[index]
        let glyphRange = manager.glyphRange(for: container)
        let textOrigin = CGPoint(x: safeInsets.leading + inset, y: safeInsets.top + 20)
        manager.drawBackground(forGlyphRange: glyphRange, at: textOrigin)
        manager.drawGlyphs(forGlyphRange: glyphRange, at: textOrigin)
        drawFooter(index, in: bounds)
    }

    private func drawFooter(_ index: Int, in bounds: CGRect) {
        let leftX = safeInsets.leading + footerHorizontalInset
        let rightX = bounds.width - safeInsets.trailing - footerHorizontalInset
        guard rightX > leftX else { return }

        let lineHeight = footerLineHeight
        let footerY = bounds.height - safeInsets.bottom - 10 - lineHeight

        let pageSuffix = isLayoutComplete ? "" : "+"
        let pageText = "\(index + 1) / \(pages.count)\(pageSuffix) 页" as NSString
        let pageSize = pageText.size(withAttributes: footerPageAttrs)
        let pageX = rightX - pageSize.width
        pageText.draw(at: CGPoint(x: pageX, y: footerY + (lineHeight - pageSize.height) / 2), withAttributes: footerPageAttrs)

        var rightCursor = pageX - 10
        if let badge = ttsBadge, !badge.isEmpty {
            let label = "♪ \(badge)" as NSString
            let badgeSize = label.size(withAttributes: footerBadgeAttrs)
            let badgeX = rightCursor - badgeSize.width
            if badgeX > leftX + 40 {
                label.draw(at: CGPoint(x: badgeX, y: footerY + (lineHeight - badgeSize.height) / 2), withAttributes: footerBadgeAttrs)
                rightCursor = badgeX - 10
            }
        }

        let titleWidth = max(0, rightCursor - leftX)
        if titleWidth > 0, !chapterTitle.isEmpty {
            let titleAttrs = footerTitleAttrs
            let titleRect = CGRect(
                x: leftX,
                y: footerY + (lineHeight - footerTitleLineHeight) / 2,
                width: titleWidth,
                height: footerTitleLineHeight
            )
            (chapterTitle as NSString).draw(with: titleRect, options: [.usesLineFragmentOrigin, .truncatesLastVisibleLine], attributes: titleAttrs, context: nil)
        }
    }
}

private final class LeafView: UIView {
    let layout: BookLayout
    let index: Int
    let isBack: Bool

    init(layout: BookLayout, index: Int, isBack: Bool) {
        self.isBack = isBack
        self.layout = layout
        self.index = index
        super.init(frame: .zero)
        isOpaque = !(isBack && layout.isDark)
        backgroundColor = isBack ? layout.backPaper : layout.paper
        isAccessibilityElement = !isBack
        accessibilityLabel = isBack ? nil : layout.pages[index].text
        accessibilityTraits = .staticText
        contentMode = .redraw
    }
    required init?(coder: NSCoder) { nil }
    override func draw(_ rect: CGRect) {
        guard isBack, let context = UIGraphicsGetCurrentContext() else {
            layout.draw(index, in: bounds)
            return
        }
        context.saveGState()
        context.translateBy(x: bounds.width, y: 0)
        context.scaleBy(x: -1, y: 1)
        context.setAlpha(0.14)
        layout.draw(index, in: bounds)
        context.restoreGState()
    }
}

struct BookPager: UIViewControllerRepresentable {
    let layout: BookLayout
    let mode: ReaderPageTurnMode
    @Binding var index: Int
    let pageCount: Int
    let highlightedParagraph: Int?
    let ttsBadge: String?
    let toggle: () -> Void
    let boundary: (Bool) -> Void

    private var highlightColor: UIColor {
        UIColor.systemOrange.withAlphaComponent(layout.isDark ? 0.24 : 0.18)
    }

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIViewController(context: Context) -> UIPageViewController {
        let pager = UIPageViewController(transitionStyle: mode == .curl ? .pageCurl : .scroll,
                                         navigationOrientation: .horizontal)
        let coordinator = context.coordinator
        layout.highlight(paragraph: highlightedParagraph, color: highlightColor)
        layout.updateTTSBadge(ttsBadge)
        // Render paper-matched reverse sides on every theme instead of UIKit's default white curl backing.
        if mode == .curl { pager.isDoubleSided = true }
        pager.delegate = coordinator
        pager.dataSource = coordinator
        pager.view.backgroundColor = layout.paper
        for subview in pager.view.subviews {
            if let scroll = subview as? UIScrollView {
                scroll.contentInsetAdjustmentBehavior = .never
            }
        }
        pager.setViewControllers([coordinator.leaf(index)], direction: .forward, animated: false)
        for gesture in pager.gestureRecognizers where gesture is UITapGestureRecognizer || mode == .instant || mode == .cover {
            gesture.isEnabled = false
        }
        pager.view.addGestureRecognizer(UITapGestureRecognizer(target: coordinator, action: #selector(Coordinator.tap)))
        for direction in [UISwipeGestureRecognizer.Direction.left, .right] {
            let swipe = UISwipeGestureRecognizer(target: coordinator, action: #selector(Coordinator.swipe))
            swipe.direction = direction
            swipe.delegate = coordinator
            pager.view.addGestureRecognizer(swipe)
        }
        return pager
    }

    func updateUIViewController(_ pager: UIPageViewController, context: Context) {
        let coordinator = context.coordinator
        let countChanged = coordinator.lastPageCount != pageCount
        coordinator.lastPageCount = pageCount
        coordinator.parent = self
        let highlightChanged = layout.highlight(paragraph: highlightedParagraph, color: highlightColor)
        let badgeChanged = layout.updateTTSBadge(ttsBadge)
        if highlightChanged || badgeChanged || countChanged {
            for controller in pager.viewControllers ?? [] {
                controller.view.setNeedsDisplay()
            }
        }
        coordinator.sync(pager)
    }

    final class Coordinator: NSObject, UIPageViewControllerDataSource, UIPageViewControllerDelegate, UIGestureRecognizerDelegate {
        var parent: BookPager
        var lastPageCount: Int
        var moving = false
        init(_ parent: BookPager) {
            self.parent = parent
            self.lastPageCount = parent.pageCount
        }

        func leaf(_ index: Int, back: Bool = false) -> UIViewController {
            parent.layout.ensureLayoutThrough(pageIndex: index)
            let controller = UIViewController()
            controller.view = LeafView(layout: parent.layout, index: index, isBack: back)
            return controller
        }

        // With the spine on the left, UIKit expects the destination first and
        // the reverse of the turning sheet second, in either direction.
        func faces(for index: Int, back: Int, in pager: UIPageViewController) -> [UIViewController] {
            pager.isDoubleSided ? [leaf(index), leaf(back, back: true)] : [leaf(index)]
        }

        func sync(_ pager: UIPageViewController) {
            guard !moving, let current = (pager.viewControllers?.first?.view as? LeafView)?.index,
                  current != parent.index, parent.layout.pages.indices.contains(parent.index) else { return }
            moving = true
            let forward = parent.index > current
            if parent.mode == .cover {
                let transition = CATransition()
                transition.type = forward ? .moveIn : .reveal
                transition.subtype = forward ? .fromRight : .fromLeft
                transition.duration = 0.24
                pager.view.layer.add(transition, forKey: "turn")
            }
            let pages = faces(for: parent.index, back: forward ? current : parent.index, in: pager)
            pager.setViewControllers(pages, direction: forward ? .forward : .reverse,
                                     animated: parent.mode == .curl || parent.mode == .slide) { [weak self, weak pager] _ in
                self?.moving = false
                if let pager { self?.sync(pager) }
            }
        }

        @objc func tap(_ gesture: UITapGestureRecognizer) {
            guard !moving, let view = gesture.view else { return }
            let x = gesture.location(in: view).x / max(1, view.bounds.width)
            if (0.30...0.70).contains(x) { parent.toggle() } else { turn(x > 0.7) }
        }

        func gestureRecognizerShouldBegin(_ gesture: UIGestureRecognizer) -> Bool {
            guard let swipe = gesture as? UISwipeGestureRecognizer, !moving else { return false }
            return parent.mode == .instant || parent.mode == .cover ||
                (swipe.direction == .left ? parent.index == parent.layout.pages.count - 1 : parent.index == 0)
        }

        func gestureRecognizer(_ gesture: UIGestureRecognizer, shouldRecognizeSimultaneouslyWith other: UIGestureRecognizer) -> Bool { true }

        @objc func swipe(_ gesture: UISwipeGestureRecognizer) { turn(gesture.direction == .left) }

        func turn(_ forward: Bool) {
            let next = parent.index + (forward ? 1 : -1)
            if forward { parent.layout.ensureLayoutThrough(pageIndex: next) }
            if parent.layout.pages.indices.contains(next) { parent.index = next }
            else { parent.boundary(forward) }
        }

        func pageViewController(_ pager: UIPageViewController, viewControllerBefore vc: UIViewController) -> UIViewController? {
            guard let page = vc.view as? LeafView else { return nil }
            if page.isBack { return leaf(page.index) }
            guard page.index > 0 else { return nil }
            return leaf(page.index - 1, back: pager.isDoubleSided)
        }
        func pageViewController(_ pager: UIPageViewController, viewControllerAfter vc: UIViewController) -> UIViewController? {
            guard let page = vc.view as? LeafView else { return nil }
            parent.layout.ensureLayoutThrough(pageIndex: page.index + 1)
            guard page.index + 1 < parent.layout.pages.count else { return nil }
            if pager.isDoubleSided && !page.isBack { return leaf(page.index, back: true) }
            return leaf(page.index + 1)
        }
        func pageViewController(_ pager: UIPageViewController, willTransitionTo pending: [UIViewController]) { moving = true }
        func pageViewController(_ pager: UIPageViewController, didFinishAnimating finished: Bool,
                                previousViewControllers: [UIViewController], transitionCompleted completed: Bool) {
            moving = false
            if completed, let page = pager.viewControllers?.first?.view as? LeafView, !page.isBack {
                parent.index = page.index
            }
            sync(pager)
        }
    }
}
#endif
