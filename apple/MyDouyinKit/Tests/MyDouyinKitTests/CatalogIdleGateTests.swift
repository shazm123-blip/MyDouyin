import Foundation
import Observation
import Testing
@testable import MyDouyinKit

@MainActor
struct CatalogIdleGateTests {
    @Observable final class Activity {
        var busy = true
        var deadline = ContinuousClock.now
    }

    @Test(.timeLimit(.minutes(1)))
    func stateChangeReleasesRemainingLanesWithoutPolling() async throws {
        let gate = CatalogIdleGate()
        let activity = Activity()
        var reads = 0
        func lane() -> Task<Bool, Never> {
            Task { @MainActor in
                await gate.wait {
                    reads += 1
                    return activity.busy ? .blocked : .readyAfter(activity.deadline)
                }
            }
        }
        let first = lane(), second = lane()
        while reads < 3 { await Task.yield() }
        let blocked = reads
        try await Task.sleep(for: .milliseconds(350))
        #expect(reads == blocked)
        first.cancel()
        #expect(await first.value == false)
        activity.busy = false
        #expect(await second.value)
    }

    @Test(.timeLimit(.minutes(1)))
    func interactionDeadlineCanBeExtendedAndCancelled() async throws {
        let gate = CatalogIdleGate()
        let first = ContinuousClock.now.advanced(by: .milliseconds(20))
        var extended: ContinuousClock.Instant?
        let ready = await gate.wait {
            // Simulate another interaction exactly when the first timer fires.
            // A delayed test executor must not race an already completed wait.
            if extended == nil && ContinuousClock.now >= first {
                extended = .now.advanced(by: .milliseconds(60))
            }
            return .readyAfter(extended ?? first)
        }
        let deadline = try #require(extended)
        #expect(ready && ContinuousClock.now >= deadline)

        var waiting = false
        let pending = Task {
            await gate.wait {
                waiting = true
                return .readyAfter(.now.advanced(by: .seconds(30)))
            }
        }
        while !waiting { await Task.yield() }
        pending.cancel()
        #expect(await pending.value == false)
        let stopped = await gate.wait { .stop }
        #expect(!stopped)
    }
}
