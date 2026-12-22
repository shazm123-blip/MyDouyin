import Foundation
import Testing
@testable import MyDouyinKit

struct AuditR8Tests {

    @Test func hongguoOnlineReservationCardIsPlayableAndOfflineReservationIsBlocked() throws {
        // Go sets isReservation=true on ALL reservation cards, and reservationOnly=true only when unplayable.
        let online = try CoreJSON.decoder().decode(
            CoreMediaCard.self,
            from: Data(#"{"source":"hongguo","id":"101","title":"已上线短剧","extra":{"isReservation":true,"reservationOnline":true}}"#.utf8)
        )
        #expect(!online.isReservationOnly)

        let upcoming = try CoreJSON.decoder().decode(
            CoreMediaCard.self,
            from: Data(#"{"source":"hongguo","id":"102","title":"待上线短剧","extra":{"isReservation":true,"reservationOnline":false,"reservationOnly":true}}"#.utf8)
        )
        #expect(upcoming.isReservationOnly)

        let offlineByFlag = try CoreJSON.decoder().decode(
            CoreMediaCard.self,
            from: Data(#"{"source":"hongguo","id":"103","title":"待上线2","extra":{"isReservation":true,"reservationOnline":false}}"#.utf8)
        )
        #expect(offlineByFlag.isReservationOnly)
    }

    @Test func wireModelsDecodePlaceholderDetailCardAndOptionalSessionObjects() throws {
        let detail = try CoreJSON.decoder().decode(
            CoreDetail.self,
            from: Data(#"{"card":{},"postBody":"正文","routes":[{"id":"r1","name":"主线","episodes":[{"index":0,"id":"e1","title":"第1集","watched":true}]}]}"#.utf8)
        )
        #expect(detail.card.id.isEmpty)
        #expect(detail.postBody == "正文")
        #expect(detail.routes.first?.episodes.first?.watched == true)

        let session = try CoreJSON.decoder().decode(
            CorePlaySession.self,
            from: Data(#"{"sessionId":"s1","source":"bili","id":"BV1","routes":[{"id":"season","name":"合集","episodes":[{"index":0,"id":"ep1","title":"P1"}]}]}"#.utf8)
        )
        #expect(session.danmaku.supported == false)
        #expect(session.actions.canLike == false)
        #expect(session.routes.first?.episodes.count == 1)

        let webdav = try CoreJSON.decoder().decode(
            CoreWebDAVResult.self,
            from: Data(#"{"logins":2,"unchanged":true}"#.utf8)
        )
        #expect(webdav.logins == 2)
        #expect(webdav.unchanged == true)
    }

    @Test func hongguoSameWorkMatchesKotlinContract() throws {
        let sameSeason = try CoreJSON.decoder().decode(
            CoreMediaCard.self,
            from: Data(#"{"source":"hongguo","id":"1","extra":{"adaptationKind":"season"}}"#.utf8)
        )
        #expect(sameSeason.isHongguoSameWork)

        let genericRec = try CoreJSON.decoder().decode(
            CoreMediaCard.self,
            from: Data(#"{"source":"hongguo","id":"2","extra":{"adaptationKind":"other"}}"#.utf8)
        )
        #expect(!genericRec.isHongguoSameWork)

        let badgeMatch = try CoreJSON.decoder().decode(
            CoreMediaCard.self,
            from: Data(#"{"source":"hongguo","id":"3","badge":"第2季"}"#.utf8)
        )
        #expect(badgeMatch.isHongguoSameWork)
    }

    @Test @MainActor func feedReloadGenerationBumpsOnlyAfterCacheClearAndForegroundReload() {
        let suite = "AuditR8Tests.FeedReload.\(UUID().uuidString)"
        let defaults = UserDefaults(suiteName: suite) ?? .standard
        defer { UserDefaults.standard.removePersistentDomain(forName: suite) }

        let store = AppStore(preferenceDefaults: defaults)
        let initialFeedGen = store.feedReloadGeneration
        store.reloadCoverBitmapsIfPurged()
        #expect(store.feedReloadGeneration == initialFeedGen)
    }

    @Test func openAITTSConfigOmitsApiKeyFromEncodedPreferencesJSON() throws {
        var cfg = OpenAITTSConfig()
        cfg.baseURL = "https://api.openai.com/v1"
        cfg.apiKey = "sk-secret-key-never-in-userdefaults"
        cfg.model = "tts-1"
        cfg.voice = "alloy"

        let data = try CoreJSON.encoder().encode(cfg)
        let text = String(decoding: data, as: UTF8.self)
        #expect(!text.contains("sk-secret-key-never-in-userdefaults"))

        // Legacy plaintext UserDefaults payload still decodes for one-time migration to Keychain.
        let legacy = Data(#"{"baseURL":"https://api.openai.com/v1","apiKey":"sk-legacy","model":"tts-1","voice":"alloy","speed":1}"#.utf8)
        let decoded = try CoreJSON.decoder().decode(OpenAITTSConfig.self, from: legacy)
        #expect(decoded.apiKey == "sk-legacy")
    }
}
