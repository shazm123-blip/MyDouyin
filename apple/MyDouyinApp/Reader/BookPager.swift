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
    let inset: CGFloat
    let paper: UIColor
    let isDark: Bool

    init(chapter: CoreReadChapter, size: CGSize, settings: ReaderSettings, theme: ReaderPaperTheme, scale: CGFloat) {
        inset = min(settings.horizontalMargin, size.width / 4)
        paper = UIColor(theme.backgroundColor)
        isDark = theme.isDark
        let width = floor(size.width - inset * 2)
        let height = floor(size.height - 68)
        let points = settings.fontSize * scale
        let base = UIFont.systemFont(ofSize: points)
        let font: UIFont
        switch settings.fontFamily {
        case .systemSans: font = base
        case .kaiti: font = UIFont(name: "STKaiti", size: points) ?? base
        case .serif, .rounded:
            let design: UIFontDescriptor.SystemDesign = settings.fontFamily == .serif ? .serif : .rounded
            font = UIFont(descriptor: base.fontDescriptor.withDesign(design) ?? base.fontDescriptor, size: points)
        }
        func append(_ value: String, title: Bool = false) {
            let style = NSMutableParagraphStyle()
            style.lineSpacing = points * max(0, settings.lineSpacingMultiplier - 1)
            style.paragraphSpacing = settings.paragraphSpacing + (title ? 8 : 0)
            style.firstLineHeadIndent = title ? 0 : points * 2
            storage.append(NSAttributedString(string: value + "\n", attributes: [
                .font: title ? UIFont.systemFont(ofSize: points + 4, weight: .semibold) : font,
                .paragraphStyle: style, .foregroundColor: UIColor(theme.textColor)
            ]))
        }
        if !chapter.title.isEmpty { append(chapter.title, title: true) }
        var ranges: [NSRange] = []
        for paragraph in chapter.paragraphs {
            let start = storage.length
            let text = paragraph.trimmingCharacters(in: .whitespacesAndNewlines)
            if !text.isEmpty { append(text) }
            ranges.append(NSRange(location: start, length: storage.length - start))
        }
        paragraphRanges = ranges
        storage.addLayoutManager(manager)
        var cursor = 0
        var paragraph = 0
        while cursor < storage.length {
            let container = NSTextContainer(size: CGSize(width: width, height: height))
            container.lineFragmentPadding = 0
            manager.addTextContainer(container)
            let glyphs = manager.glyphRange(for: container)
            let range = manager.characterRange(forGlyphRange: glyphs, actualGlyphRange: nil)
            guard NSMaxRange(range) > cursor else { break }
            cursor = NSMaxRange(range)
            while paragraph < ranges.count && NSMaxRange(ranges[paragraph]) <= range.location { paragraph += 1 }
            var indices: [Int] = []
            var i = paragraph
            while i < ranges.count && ranges[i].location < cursor {
                if ranges[i].length > 0 { indices.append(i) }
                i += 1
            }
            starts.append(range.location)
            pages.append(.init(id: pages.count, text: storage.attributedSubstring(from: range).string,
                               firstParagraphIndex: indices.first ?? 0, paragraphIndices: indices))
        }
    }

    @discardableResult
    func highlight(paragraph: Int?, color: UIColor) -> Bool {
        guard highlightedParagraph != paragraph else { return false }
        highlightedParagraph = paragraph
        storage.beginEditing()
        storage.removeAttribute(.backgroundColor, range: NSRange(location: 0, length: storage.length))
        if let paragraph, paragraphRanges.indices.contains(paragraph) {
            let range = paragraphRanges[paragraph]
            if range.length > 0 {
                storage.addAttribute(.backgroundColor, value: color, range: range)
            }
        }
        storage.endEditing()
        return true
    }

    func pageIndex(forParagraph paragraph: Int, progress: Double = 0) -> Int {
        guard !starts.isEmpty else { return 0 }
        guard paragraphRanges.indices.contains(paragraph) else {
            return CoreTextPaginator.pageIndex(in: pages, forParagraph: paragraph, progress: progress)
        }
        let range = paragraphRanges[paragraph]
        guard range.length > 0 else {
            return CoreTextPaginator.pageIndex(in: pages, forParagraph: paragraph, progress: progress)
        }
        let clamped = min(max(0, progress), 0.9999)
        let offset = range.location + Int(Double(max(0, range.length - 1)) * clamped)
        return starts.lastIndex(where: { $0 <= offset }) ?? 0
    }

    func draw(_ index: Int) {
        let container = manager.textContainers[index]
        let glyphRange = manager.glyphRange(for: container)
        manager.drawBackground(forGlyphRange: glyphRange, at: CGPoint(x: inset, y: 20))
        manager.drawGlyphs(forGlyphRange: glyphRange, at: CGPoint(x: inset, y: 20))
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
        isOpaque = !isBack
        backgroundColor = isBack ? UIColor.black.withAlphaComponent(0.84) : layout.paper
        isAccessibilityElement = !isBack
        accessibilityLabel = isBack ? nil : layout.pages[index].text
        accessibilityTraits = .staticText
        contentMode = .redraw
    }
    required init?(coder: NSCoder) { nil }
    override func draw(_ rect: CGRect) {
        guard isBack, let context = UIGraphicsGetCurrentContext() else {
            layout.draw(index)
            return
        }
        context.saveGState()
        context.translateBy(x: bounds.width, y: 0)
        context.scaleBy(x: -1, y: 1)
        context.setAlpha(0.14)
        layout.draw(index)
        context.restoreGState()
    }
}

struct BookPager: UIViewControllerRepresentable {
    let layout: BookLayout
    let mode: ReaderPageTurnMode
    @Binding var index: Int
    let highlightedParagraph: Int?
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
        // UIKit composites single-sided curls over white, even on OLED paper.
        if mode == .curl { pager.isDoubleSided = layout.isDark }
        pager.delegate = coordinator
        pager.dataSource = coordinator
        pager.view.backgroundColor = layout.paper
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
        coordinator.parent = self
        if layout.highlight(paragraph: highlightedParagraph, color: highlightColor) {
            for controller in pager.viewControllers ?? [] {
                controller.view.setNeedsDisplay()
            }
        }
        coordinator.sync(pager)
    }

    final class Coordinator: NSObject, UIPageViewControllerDataSource, UIPageViewControllerDelegate, UIGestureRecognizerDelegate {
        var parent: BookPager
        var moving = false
        init(_ parent: BookPager) { self.parent = parent }

        func leaf(_ index: Int, back: Bool = false) -> UIViewController {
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
            guard let page = vc.view as? LeafView, page.index + 1 < parent.layout.pages.count else { return nil }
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
