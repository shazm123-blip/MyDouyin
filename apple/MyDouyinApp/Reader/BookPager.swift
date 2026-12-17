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
    let inset: CGFloat
    let paper: UIColor

    init(chapter: CoreReadChapter, size: CGSize, settings: ReaderSettings, theme: ReaderPaperTheme, scale: CGFloat) {
        inset = min(settings.horizontalMargin, size.width / 4)
        paper = UIColor(theme.backgroundColor)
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

    func draw(_ index: Int) {
        let container = manager.textContainers[index]
        manager.drawGlyphs(forGlyphRange: manager.glyphRange(for: container), at: CGPoint(x: inset, y: 20))
    }
}

private final class LeafView: UIView {
    let layout: BookLayout
    let index: Int

    init(layout: BookLayout, index: Int) {
        self.layout = layout
        self.index = index
        super.init(frame: .zero)
        backgroundColor = layout.paper
        isAccessibilityElement = true
        accessibilityLabel = layout.pages[index].text
        accessibilityTraits = .staticText
        contentMode = .redraw
    }
    required init?(coder: NSCoder) { nil }
    override func draw(_ rect: CGRect) { layout.draw(index) }
}

struct BookPager: UIViewControllerRepresentable {
    let layout: BookLayout
    let mode: ReaderPageTurnMode
    @Binding var index: Int
    let toggle: () -> Void
    let boundary: (Bool) -> Void

    func makeCoordinator() -> Coordinator { Coordinator(self) }

    func makeUIViewController(context: Context) -> UIPageViewController {
        let pager = UIPageViewController(transitionStyle: mode == .curl ? .pageCurl : .scroll,
                                         navigationOrientation: .horizontal)
        let coordinator = context.coordinator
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
        coordinator.sync(pager)
    }

    final class Coordinator: NSObject, UIPageViewControllerDataSource, UIPageViewControllerDelegate, UIGestureRecognizerDelegate {
        var parent: BookPager
        var moving = false
        init(_ parent: BookPager) { self.parent = parent }

        func leaf(_ index: Int) -> UIViewController {
            let controller = UIViewController()
            controller.view = LeafView(layout: parent.layout, index: index)
            controller.view.tag = index
            return controller
        }

        func sync(_ pager: UIPageViewController) {
            guard !moving, let current = pager.viewControllers?.first?.view.tag,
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
            pager.setViewControllers([leaf(parent.index)], direction: forward ? .forward : .reverse,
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
            vc.view.tag > 0 ? leaf(vc.view.tag - 1) : nil
        }
        func pageViewController(_ pager: UIPageViewController, viewControllerAfter vc: UIViewController) -> UIViewController? {
            let next = vc.view.tag + 1
            return next < parent.layout.pages.count ? leaf(next) : nil
        }
        func pageViewController(_ pager: UIPageViewController, willTransitionTo pending: [UIViewController]) { moving = true }
        func pageViewController(_ pager: UIPageViewController, didFinishAnimating finished: Bool,
                                previousViewControllers: [UIViewController], transitionCompleted completed: Bool) {
            moving = false
            if completed, let index = pager.viewControllers?.first?.view.tag { parent.index = index }
            sync(pager)
        }
    }
}
#endif
