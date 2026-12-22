import Testing
@testable import MyDouyinKit

struct AuditPerfP0Tests {
    @MainActor @Test func memoryPressureDoesNotPurgeAndImmediatelyReloadForegroundBrowseCovers() async {
        let store = AppStore()
        let initialPurge = store.memoryPurgeGeneration
        let initialReload = store.coverReloadGeneration

        // Foreground browse (no active video/reader): must not purge visible bitmaps
        // only to trigger an immediate full-screen decode storm.
        await store.handleMemoryPressure()
        #expect(store.memoryPurgeGeneration == initialPurge)
        #expect(store.coverReloadGeneration == initialReload)

        // When browse covers are obscured by the reader, purging them is safe and
        // must not immediately reload until the reader closes.
        store.activeReaderCard = CoreMediaCard(
            source: "fanqie",
            id: "book-1",
            title: "测试小说"
        )
        await store.handleMemoryPressure()
        #expect(store.memoryPurgeGeneration == initialPurge &+ 1)
        #expect(store.coverReloadGeneration == initialReload)

        // Closing the reader triggers the deferred reload once back on the browse grid.
        store.activeReaderCard = nil
        #expect(store.coverReloadGeneration == initialReload &+ 1)
    }
}
