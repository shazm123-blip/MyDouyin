import Foundation

@MainActor
enum PlaybackCountdown {
    static func start(seconds: Int, tick: @escaping @MainActor (Int) -> Void) -> Task<Void, Never> {
        let deadline = ContinuousClock.now + .seconds(seconds)
        return Task {
            while !Task.isCancelled {
                do { try await Task.sleep(for: .seconds(1)) } catch { return }
                guard !Task.isCancelled else { return }
                let remaining = ContinuousClock.now.duration(to: deadline).components
                let value = max(0, Int(remaining.seconds) + (remaining.attoseconds > 0 ? 1 : 0))
                tick(value)
                if value == 0 { return }
            }
        }
    }
}
