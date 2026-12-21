import Foundation
import Testing
@testable import MyDouyinKit

@Suite struct CatalogPolicyTests {
    @Test func playbackLabelsPreservePickerValues() {
        let rates = Set(PlaybackSpeed.video + PlaybackSpeed.audio + PlaybackSpeed.defaults)
        #expect(rates == Set([0.5, 0.75, 1, 1.25, 1.5, 1.75, 2, 2.5, 3]))
        for name in ["zh_CN", "en_US", "fr_FR"] {
            let locale = Locale(identifier: name)
            for rate in rates {
                let text = PlaybackSpeed.label(rate, locale: locale)
                let number = String(text.dropLast())
                #expect(text.last == "×")
                #expect(PlaybackSpeed.label(rate, spoken: true, locale: locale) == number + " 倍")
                #expect(Double(number.replacingOccurrences(of: ",", with: ".")) == rate)
            }
            #expect(PlaybackSpeed.label(1, locale: locale) == "1×")
            #expect(PlaybackSpeed.label(1.25, locale: locale) == (name == "fr_FR" ? "1,25×" : "1.25×"))
        }
    }

    @Test func oldPreferencesKeepWarmupEnabled() throws {
        var preferences = try JSONDecoder().decode(AppLocalPreferences.self, from: Data("{}".utf8))
        #expect(preferences.warmCatalogsOnLaunch)
        #expect(!preferences.pauseCatalogsOnLowData)
        preferences.pauseCatalogsOnLowData = true
        let data = try JSONEncoder().encode(preferences)
        #expect(try JSONDecoder().decode(AppLocalPreferences.self, from: data).pauseCatalogsOnLowData)
    }

    @Test @MainActor func lowDataPauseOnlyCancelsSpeculativeWork() async throws {
        typealias Policy = AppStore.CatalogNetworkPolicy
        #expect(Policy(connected: false, constrained: true, pauseOnLowData: true) == .offline)
        #expect(Policy(connected: true, constrained: false, pauseOnLowData: true) == .ready)
        let constrained = Policy(connected: true, constrained: true, pauseOnLowData: true)
        #expect(constrained == .paused)
        let name = UUID().uuidString
        let defaults = try #require(UserDefaults(suiteName: name))
        defer { defaults.removePersistentDomain(forName: name) }
        let store = AppStore(preferenceDefaults: defaults)
        store.preferences.pauseCatalogsOnLowData = true
        store.updateCatalogNetwork(.ready)
        let background = Task { @MainActor in }
        let claimed = Task { @MainActor in }
        let id = UUID()
        store.trackPrefetch(background, id: UUID())
        store.trackPrefetch(claimed, id: id)
        store.releasePrefetch(id)
        store.updateCatalogNetwork(constrained)
        #expect(background.isCancelled)
        #expect(!claimed.isCancelled)
        #expect(!store.allowsCatalogPrefetch)
        #expect(store.catalogPreloadStatus == "低数据模式下暂停")
        var calls = 0
        await store.runCatalogRequest(prefetch: true) { calls += 1 }
        #expect(calls == 0)
        await store.runCatalogRequest(prefetch: false) { calls += 1 }
        #expect(calls == 1)
        store.updateCatalogNetwork(.ready)
        #expect(store.allowsCatalogPrefetch == !ProcessInfo.processInfo.isLowPowerModeEnabled)
        store.preferences.warmCatalogsOnLaunch = false
        #expect(!store.allowsCatalogPrefetch)
    }
}
