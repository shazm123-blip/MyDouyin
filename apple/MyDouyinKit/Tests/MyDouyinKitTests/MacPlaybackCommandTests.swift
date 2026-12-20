#if os(macOS)
import AppKit
import SwiftUI
import Testing
@testable import MyDouyinKit

struct MacPlaybackCommandTests {
    typealias Command = MacPlaybackCommand

    @Test func reservesPrintingEditingAndNavigation() {
        let reserved: Set<KeyEquivalent> = ["p", "d", .leftArrow, .rightArrow, "[", "]"]
        let shortcuts = Command.allCases.compactMap(\.shortcut)
        #expect(shortcuts.count == 6)
        for key in shortcuts {
            #expect(!reserved.contains(key.key))
            #expect(key.modifiers.contains(.command))
            #expect(shortcuts.filter { $0.key == key.key && $0.modifiers == key.modifiers }.count == 1)
        }
    }

    @Test func playerKeysYieldToTextNavigationAndFullKeyboardAccess() {
        for flags: NSEvent.ModifierFlags in [.command, .option, .control, .shift, [.shift, .command]] {
            #expect(!Command.acceptsPlayerKey(modifiers: flags, editing: false, fullKeyboardAccess: false))
        }
        #expect(!Command.acceptsPlayerKey(modifiers: [], editing: true, fullKeyboardAccess: false))
        #expect(!Command.acceptsPlayerKey(modifiers: [], editing: false, fullKeyboardAccess: true))
        #expect(Command.acceptsPlayerKey(modifiers: [], editing: false, fullKeyboardAccess: true, exitingTheater: true))
        #expect(!Command.acceptsPlayerKey(modifiers: [], editing: true, fullKeyboardAccess: true, exitingTheater: true))
        #expect(Command.acceptsPlayerKey(modifiers: [.numericPad, .function], editing: false, fullKeyboardAccess: false))
    }

    @Test func availableCommandsFollowFocusedSession() {
        func commands(_ target: Command.Target) -> [Command] {
            Command.allCases.filter { $0.enabled(for: target) }
        }
        #expect(commands(.inactive).isEmpty)
        #expect(commands(.narration) == [.toggle])
        #expect(commands(.audio) == [.toggle, .backward, .forward])
        #expect(commands(.auxiliary(live: false)) == [.toggle, .backward, .forward])
        #expect(commands(.auxiliary(live: true)) == [.toggle])
        #expect(commands(.video(live: true, position: 0, count: 0, danmaku: false)) == [.toggle, .sidebar])
        #expect(commands(.video(live: false, position: 0, count: 2, danmaku: true)) ==
                [.toggle, .backward, .forward, .next, .danmaku, .sidebar])
        #expect(commands(.video(live: false, position: 1, count: 2, danmaku: false)) ==
                [.toggle, .backward, .forward, .previous, .sidebar])
    }
}
#endif
