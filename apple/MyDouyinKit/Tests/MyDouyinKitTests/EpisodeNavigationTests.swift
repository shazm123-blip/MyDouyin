import Foundation
import Testing
@testable import MyDouyinKit

@Suite(.serialized) @MainActor
struct EpisodeNavigationTests {
    private func album(_ index: Int, indices: [Int] = [5, 8, 12]) -> CorePlaySession {
        var session = CorePlaySession(sessionId: "album-\(index)", source: "ximalaya", id: "42",
                                      streamUrl: "http://127.0.0.1:1/")
        session.episodes = indices.map { CoreEpisode(index: $0) }
        session.currentEpisodeIndex = index
        return session
    }

    @Test func neighborsFollowDisplayedOrder() {
        for (index, previous, next) in [(5, nil, 8), (8, 5, 12), (12, 8, nil)] as [(Int, Int?, Int?)] {
            let item = album(index)
            #expect(item.previousEpisode?.index == previous)
            #expect(item.nextEpisode?.index == next)
        }
        #expect(album(0, indices: [0, 1]).nextEpisode?.index == 1)
        for item in [album(0, indices: []), album(0, indices: [0]), album(-1), album(1), album(.min), album(.max)] {
            #expect(item.nextEpisode == nil)
            #expect(item.previousEpisode == nil)
        }
    }

    @Test func remoteAvailabilityFollowsQueueAndPlayerOwnership() async throws {
        let store = AppStore()
        let client = try CoreClient(endpoint: CoreEndpoint(apiBaseUrl: "http://127.0.0.1"))
        let audio = store.audioEngine
        defer { audio.stop() }
        #expect(store.remoteTrackControls == .init(source: .none, previous: false, next: false))
        for index in [5, 8, 12] {
            await audio.load(session: album(index), client: client, albumRule: AlbumAudioRule())
            #expect(store.remoteTrackControls == .init(source: .audio, previous: index != 5, next: index != 12))
        }
        var video = album(0, indices: [0])
        video.source = "hongguo"
        video.nextCard = CoreMediaCard(source: "hongguo", id: "2", title: "第二季")
        store.activeVideoSession = video
        #expect(store.remoteTrackControls == .init(source: .video, previous: false, next: true))
        store.activeVideoSession = nil
        #expect(store.remoteTrackControls == .init(source: .audio, previous: true, next: false))
        audio.stop()
        #expect(store.remoteTrackControls.source == .none)
    }
}
