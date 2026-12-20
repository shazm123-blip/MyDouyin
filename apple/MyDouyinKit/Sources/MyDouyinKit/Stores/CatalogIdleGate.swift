import Foundation
import Observation

/// All platform lanes share one observation and at most one quiet-period timer.
/// Cancellation removes only that lane. The last waiter releases the timer
/// and power notification even if the observed state never changes.
@MainActor
final class CatalogIdleGate {
    enum State {
        case stop, blocked, readyAfter(ContinuousClock.Instant)
    }

    private var waiters: [UUID: CheckedContinuation<Void, Never>] = [:]
    private var timer: Task<Void, Never>?
    private var powerObserver: NSObjectProtocol?
    private var generation = 0

    func wait(_ state: () -> State) async -> Bool {
        while !Task.isCancelled {
            switch state() {
            case .stop: return false
            case .readyAfter(let deadline) where deadline <= .now: return true
            default: break
            }
            let id = UUID()
            await withTaskCancellationHandler {
                await withCheckedContinuation { continuation in
                    waiters[id] = continuation
                    if waiters.count == 1 { observe(state) }
                }
            } onCancel: {
                Task { @MainActor [weak self] in self?.cancel(id) }
            }
        }
        return false
    }

    private func observe(_ state: () -> State) {
        let current = generation
        let changed: @Sendable () -> Void = { [weak self] in
            Task { @MainActor in
                guard let self, self.generation == current else { return }
                self.wake()
            }
        }
        powerObserver = NotificationCenter.default.addObserver(
            forName: .NSProcessInfoPowerStateDidChange, object: nil, queue: nil
        ) { _ in changed() }
        switch withObservationTracking(state, onChange: changed) {
        case .stop: wake()
        case .blocked: break
        case .readyAfter(let deadline):
            timer = Task { [weak self] in
                do { try await Task.sleep(until: deadline, clock: .continuous) } catch { return }
                guard self?.generation == current else { return }
                self?.wake()
            }
        }
    }

    func wake() {
        let pending = waiters
        waiters.removeAll()
        reset()
        for waiter in pending.values { waiter.resume() }
    }

    private func cancel(_ id: UUID) {
        guard let waiter = waiters.removeValue(forKey: id) else { return }
        if waiters.isEmpty { reset() }
        waiter.resume()
    }

    private func reset() {
        generation &+= 1
        timer?.cancel()
        timer = nil
        if let powerObserver { NotificationCenter.default.removeObserver(powerObserver) }
        powerObserver = nil
    }
}
