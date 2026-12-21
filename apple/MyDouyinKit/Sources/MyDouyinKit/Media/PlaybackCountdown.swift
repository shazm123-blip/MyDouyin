import Foundation
import Observation

/// Belongs to the playback queue, not an individual AVPlayerItem.
@Observable
@MainActor
final class PlaybackCountdown {
    private(set) var selection = 0
    private(set) var remaining: Int?
    private(set) var expiration = 0
    private var deadline: ContinuousClock.Instant?
    @ObservationIgnored private var task: Task<Void, Never>?
    @ObservationIgnored private var inBackground = false
    @ObservationIgnored private(set) var sleepLoopStarts = 0

    @ObservationIgnored private var onExpire: (@MainActor () -> Void)?

    var isBackgroundMode: Bool { inBackground }

    deinit { task?.cancel() }

    func cancel() {
        task?.cancel()
        task = nil
        onExpire = nil
        deadline = nil
        selection = 0
        remaining = nil
    }

    func setBackgroundMode(_ background: Bool) {
        guard inBackground != background else { return }
        inBackground = background
        guard deadline != nil else { return }
        if !background, expireIfDue() { return }
        scheduleTask()
    }

    func set(minutes: Int, onExpire: @escaping @MainActor () -> Void) {
        cancel()
        guard minutes != 0 else { return }
        selection = minutes < 0 ? -1 : minutes
        guard minutes > 0 else {
            remaining = -1
            return
        }
        self.onExpire = onExpire
        remaining = minutes * 60
        deadline = .now + .seconds(minutes * 60)
        scheduleTask()
    }

    private func scheduleTask() {
        task?.cancel()
        task = nil
        guard let targetDeadline = deadline else { return }
        sleepLoopStarts &+= 1
        if inBackground {
            task = Task { [weak self] in
                do { try await Task.sleep(until: targetDeadline, clock: .continuous) } catch { return }
                guard !Task.isCancelled, let self else { return }
                _ = self.expireIfDue()
            }
        } else {
            task = Task { [weak self] in
                while !Task.isCancelled {
                    do { try await Task.sleep(for: .seconds(1)) } catch { return }
                    guard !Task.isCancelled, let self else { return }
                    if self.expireIfDue() { return }
                }
            }
        }
    }

    /// Recheck at media boundaries too, in case the app suspended between ticks.
    func expireIfDue(now: ContinuousClock.Instant = .now) -> Bool {
        guard let deadline else { return false }
        if now >= deadline {
            expiration &+= 1
            let action = onExpire
            cancel()
            action?()
            return true
        }
        let left = now.duration(to: deadline).components
        remaining = Int(left.seconds) + (left.attoseconds > 0 ? 1 : 0)
        return false
    }

    func stopAtEnd() -> Bool {
        if selection == -1 {
            cancel()
            return true
        }
        return expireIfDue()
    }
}
