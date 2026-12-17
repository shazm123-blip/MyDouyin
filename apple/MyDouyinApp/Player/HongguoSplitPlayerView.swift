import MyDouyinKit
import SwiftUI

/// Compatibility wrapper delegating Hongguo playback to the unified adaptive `VideoPlayerView`,
/// ensuring identical touch/keyboard gestures, real aspect detection, grouped episodes, and season switching.
public struct HongguoSplitPlayerView: View {
    public let session: CorePlaySession
    public let onClose: () -> Void

    public init(session: CorePlaySession, onClose: @escaping () -> Void) {
        self.session = session
        self.onClose = onClose
    }

    public var body: some View {
        VideoPlayerView(session: session, onClose: onClose)
    }
}
