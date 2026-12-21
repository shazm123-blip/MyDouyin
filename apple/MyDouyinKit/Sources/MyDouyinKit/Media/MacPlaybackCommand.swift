import SwiftUI
#if os(macOS)
import AppKit
#endif

public enum MacPlaybackCommand: CaseIterable, Sendable {
    case toggle, backward, forward, previous, next, danmaku, sidebar

    public var shortcut: KeyboardShortcut? {
        switch self {
        case .toggle: KeyboardShortcut("k", modifiers: [.option, .command])
        case .backward: KeyboardShortcut("j", modifiers: [.option, .command])
        case .forward: KeyboardShortcut("l", modifiers: [.option, .command])
        case .previous: KeyboardShortcut("j", modifiers: [.option, .command, .shift])
        case .next: KeyboardShortcut("l", modifiers: [.option, .command, .shift])
        case .danmaku: nil
        case .sidebar: KeyboardShortcut("b", modifiers: [.command, .shift])
        }
    }

    public enum Target {
        case inactive, narration, audio
        case auxiliary(live: Bool)
        case video(live: Bool, position: Int, count: Int, danmaku: Bool)
    }

    public func enabled(for target: Target) -> Bool {
        switch target {
        case .inactive: return false
        case .narration: return self == .toggle
        case .audio: return self == .toggle || self == .backward || self == .forward
        case .auxiliary(let live):
            return self == .toggle || (!live && (self == .backward || self == .forward))
        case let .video(live, position, count, danmaku):
            switch self {
            case .toggle, .sidebar: return true
            case .backward, .forward: return !live
            case .previous, .next:
                return VideoPlaybackEngine.stepEpisodePosition(currentPos: position, totalCount: count,
                                                               delta: self == .previous ? -1 : 1) != nil
            case .danmaku: return danmaku
            }
        }
    }

    #if os(macOS)
    /// Bare player keys yield to focus navigation, editing and menu equivalents.
    public static func acceptsPlayerKey(
        modifiers: NSEvent.ModifierFlags, editing: Bool, fullKeyboardAccess: Bool, exitingTheater: Bool = false
    ) -> Bool {
        !editing && (!fullKeyboardAccess || exitingTheater) &&
            modifiers.intersection([.command, .option, .control, .shift]).isEmpty
    }
    #endif
}
