import Foundation

/// Keep per-part positions when the hub switches its single entry to a different part.
enum OfflineProgress {
    static let maxStoredEntries = 128
    private static let indexKey = "offline.progress._lru"

    static func key(_ source: String, _ id: String) -> String {
        "offline.progress." + Data(source.utf8).base64EncodedString() + "." + id
    }

    static func part(_ session: CorePlaySession) -> String {
        let id = session.episodes.first?.id ?? ""
        return id.isEmpty ? "index-\(session.currentEpisodeIndex)" : "id-" + id
    }

    static func save(_ session: CorePlaySession, position: Int, duration: Int, defaults: UserDefaults = .standard) {
        let name = key(session.source, session.id)
        var parts = defaults.dictionary(forKey: name) ?? [:]
        parts[part(session)] = resumable(position, duration)
        parts["updated-" + part(session)] = Date()
        defaults.set(parts, forKey: name)
        recordLRUKey(name, defaults: defaults)
    }

    private static func recordLRUKey(_ name: String, defaults: UserDefaults) {
        var order = defaults.stringArray(forKey: indexKey) ?? []
        order.removeAll { $0 == name }
        order.append(name)
        while order.count > maxStoredEntries {
            let evicted = order.removeFirst()
            defaults.removeObject(forKey: evicted)
        }
        defaults.set(order, forKey: indexKey)
    }

    static func start(for session: CorePlaySession, history: CoreMediaCard?, defaults: UserDefaults = .standard) -> Int {
        let parts = defaults.dictionary(forKey: key(session.source, session.id))
        let saved = parts?[part(session)] as? Int
        if let history, history.id == session.id, history.source == session.source,
           max(0, history.episode - 1) == session.currentEpisodeIndex,
           history.ref == 0 || history.ref == session.episodes.first?.ref {
            if let saved, let timestamp = parts?["updated-" + part(session)] as? Date {
                guard let raw = history.watchedAt,
                      let watched = (try? Date(raw, strategy: .iso8601.time(includingFractionalSeconds: true)))
                        ?? (try? Date(raw, strategy: .iso8601)),
                      watched > timestamp else { return saved }
            }
            return resumable(history.progressSec, history.durationSec)
        }
        return saved ?? 0
    }

    private static func resumable(_ position: Int, _ duration: Int) -> Int {
        position >= 3 && (duration <= 0 || position < duration - 3) ? position : 0
    }
}
