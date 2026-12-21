import Foundation

public struct CachedBookSummary: Codable, Sendable, Hashable, Identifiable {
    public let bookId: String
    public var bookTitle: String
    public var author: String
    public var cover: String
    public var cachedChapterCount: Int
    public var totalChapters: Int
    public var sizeBytes: Int64
    public var updatedAt: Date

    public var id: String { bookId }

    /// Resolves the best displayable cover URL for this cached book, synthesizing
    /// the Core public cover endpoint when a legacy loopback URL was stripped.
    public func resolvedCoverURL(client: CoreClient?) -> String {
        let trimmed = cover.trimmingCharacters(in: .whitespacesAndNewlines)
        if !trimmed.isEmpty { return trimmed }
        return client?.publicCoverURL(source: AppleMode.fanqie.rawValue, mediaID: bookId) ?? ""
    }
}

/// Offline chapter cache for Fanqie novels (supports caching next 50 / 100 / full book).
/// Enables instant zero-network reading and Apple `AVSpeechSynthesizer` offline listening.
public actor OfflineBookCache {
    public static let shared = OfflineBookCache()

    private let rootDir: URL
    // In-actor incremental index avoids O(chapters) directory rescans on every saveChapter / refreshMeta.
    private var chapterSizesByBook: [String: [String: Int64]] = [:]
    private var chapterTotalBytesByBook: [String: Int64] = [:]
    private var summaryByBook: [String: CachedBookSummary] = [:]
    private var loadedSummaries = false
    private(set) var directoryScanCount = 0

    public init(rootDir: URL? = nil) {
        if let rootDir {
            self.rootDir = rootDir
        } else {
            let support = (try? FileManager.default.url(
                for: .applicationSupportDirectory,
                in: .userDomainMask,
                appropriateFor: nil,
                create: true
            )) ?? FileManager.default.temporaryDirectory
            self.rootDir = support.appending(path: "MyDouyinApple/OfflineBooks", directoryHint: .isDirectory)
        }
        try? FileManager.default.createDirectory(at: self.rootDir, withIntermediateDirectories: true)
        Self.excludeFromBackup(self.rootDir)
    }

    private static func excludeFromBackup(_ url: URL) {
        var dir = url
        var values = URLResourceValues()
        values.isExcludedFromBackup = true
        try? dir.setResourceValues(values)
    }

    public func chapter(bookId: String, itemId: String) -> CoreReadChapter? {
        let url = chapterFileURL(bookId: bookId, itemId: itemId)
        guard let data = try? Data(contentsOf: url) else { return nil }
        return try? CoreJSON.decoder().decode(CoreReadChapter.self, from: data)
    }

    @discardableResult
    public func saveChapter(_ chapter: CoreReadChapter, author: String = "", cover: String = "", deferMeta: Bool = false) -> Bool {
        guard !chapter.bookId.isEmpty, !chapter.itemId.isEmpty, !chapter.paragraphs.isEmpty else { return false }
        let encodedCount: Int64
        let hadPending: Bool
        let createdNewDir: Bool
        do {
            let dir = bookDirectory(bookId: chapter.bookId)
            createdNewDir = !FileManager.default.fileExists(atPath: dir.path)
            try FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
            let marker = dir.appending(path: ".index-pending")
            hadPending = FileManager.default.fileExists(atPath: marker.path)
            if deferMeta && !hadPending {
                try Data().write(to: marker, options: .atomic)
            }
            let data = try CoreJSON.encoder().encode(chapter)
            encodedCount = Int64(data.count)
            try data.write(to: chapterFileURL(bookId: chapter.bookId, itemId: chapter.itemId), options: .atomic)
        } catch { return false }
        let safeItem = Self.safePathComponent(chapter.itemId, avoidReserved: true)
        if createdNewDir && chapterSizesByBook[chapter.bookId] == nil {
            chapterSizesByBook[chapter.bookId] = [:]
            chapterTotalBytesByBook[chapter.bookId] = 0
        }
        if var sizes = chapterSizesByBook[chapter.bookId] {
            let prevSize = sizes[safeItem] ?? 0
            sizes[safeItem] = encodedCount
            chapterSizesByBook[chapter.bookId] = sizes
            let prevTotal = chapterTotalBytesByBook[chapter.bookId] ?? 0
            chapterTotalBytesByBook[chapter.bookId] = max(0, prevTotal + (encodedCount - prevSize))
        }
        if deferMeta {
            return true
        }
        if !hadPending, let sizes = chapterSizesByBook[chapter.bookId], let prev = summaryByBook[chapter.bookId] {
            let safeCover = Self.persistableCover(cover)
            let summary = CachedBookSummary(
                bookId: chapter.bookId,
                bookTitle: chapter.bookTitle.isEmpty ? prev.bookTitle : chapter.bookTitle,
                author: author.isEmpty ? prev.author : author,
                cover: safeCover.isEmpty ? Self.persistableCover(prev.cover) : safeCover,
                cachedChapterCount: sizes.count,
                totalChapters: max(chapter.total, prev.totalChapters),
                sizeBytes: chapterTotalBytesByBook[chapter.bookId] ?? prev.sizeBytes,
                updatedAt: Date()
            )
            return persistSummary(summary)
        }
        return refreshMeta(bookId: chapter.bookId, title: chapter.bookTitle, author: author, cover: cover, totalChapters: chapter.total)
    }

    @discardableResult
    public func refreshMeta(bookId: String, title: String = "", author: String = "", cover: String = "", totalChapters: Int = 0) -> Bool {
        guard !bookId.isEmpty else { return false }
        return updateMeta(bookId: bookId, title: title, author: author, cover: Self.persistableCover(cover), totalChapters: totalChapters)
    }

    static func persistableCover(_ raw: String) -> String {
        let unwrapped = ImagePipeline.unwrapProxyURL(raw)
        guard !unwrapped.isEmpty, !unwrapped.hasPrefix("cached-cover:") else { return "" }
        if let parsed = URL(string: unwrapped), NetworkPrivacy.isCoreAddress(parsed) {
            return ""
        }
        return unwrapped
    }

    public func cachedItemIDs(bookId: String) -> Set<String> {
        if let sizes = chapterSizesByBook[bookId] {
            return Set(sizes.keys)
        }
        let dir = bookDirectory(bookId: bookId)
        guard let files = try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: [.fileSizeKey]) else { return [] }
        directoryScanCount &+= 1
        var sizes: [String: Int64] = [:]
        var bytes: Int64 = 0
        for file in files where file.lastPathComponent != "_meta.json" && file.pathExtension == "json" {
            let itemKey = String(file.lastPathComponent.dropLast(5))
            let size = Int64((try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0)
            sizes[itemKey] = size
            bytes += size
        }
        if !sizes.isEmpty {
            chapterSizesByBook[bookId] = sizes
            chapterTotalBytesByBook[bookId] = bytes
        }
        return Set(sizes.keys)
    }

    public func hasChapter(bookId: String, itemId: String) -> Bool {
        guard !bookId.isEmpty, !itemId.isEmpty else { return false }
        let safeKey = Self.safePathComponent(itemId, avoidReserved: true)
        return cachedItemIDs(bookId: bookId).contains(safeKey)
    }

    public func listBooks() -> [CachedBookSummary] {
        if loadedSummaries {
            return summaryByBook.values.sorted { $0.updatedAt > $1.updatedAt }
        }
        guard let entries = try? FileManager.default.contentsOfDirectory(at: rootDir, includingPropertiesForKeys: nil) else {
            return []
        }
        var results: [CachedBookSummary] = []
        for dir in entries where dir.hasDirectoryPath {
            let metaURL = dir.appending(path: "_meta.json")
            if let data = try? Data(contentsOf: metaURL),
               let summary = try? CoreJSON.decoder().decode(CachedBookSummary.self, from: data) {
                // An existing index may also be stale after an interrupted batch.
                if FileManager.default.fileExists(atPath: dir.appending(path: ".index-pending").path),
                   bookDirectory(bookId: summary.bookId).standardizedFileURL == dir.standardizedFileURL,
                   updateMeta(bookId: summary.bookId, title: "", author: "", cover: "", totalChapters: 0, forceScan: true),
                   let repaired = try? Data(contentsOf: metaURL),
                   let current = try? CoreJSON.decoder().decode(CachedBookSummary.self, from: repaired) {
                    results.append(current)
                } else {
                    let safeCover = Self.persistableCover(summary.cover)
                    if safeCover != summary.cover {
                        results.append(CachedBookSummary(
                            bookId: summary.bookId,
                            bookTitle: summary.bookTitle,
                            author: summary.author,
                            cover: safeCover,
                            cachedChapterCount: summary.cachedChapterCount,
                            totalChapters: summary.totalChapters,
                            sizeBytes: summary.sizeBytes,
                            updatedAt: summary.updatedAt
                        ))
                    } else {
                        results.append(summary)
                    }
                }
            } else if let files = try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: nil) {
                // A batch can be interrupted after writing a chapter but before writing the index.
                for file in files where file.pathExtension == "json" && file != metaURL {
                    guard let data = try? Data(contentsOf: file),
                          let chapter = try? CoreJSON.decoder().decode(CoreReadChapter.self, from: data),
                          bookDirectory(bookId: chapter.bookId).standardizedFileURL == dir.standardizedFileURL,
                          updateMeta(bookId: chapter.bookId, title: chapter.bookTitle, author: "", cover: "", totalChapters: chapter.total, forceScan: true),
                          let saved = try? Data(contentsOf: metaURL),
                          let summary = try? CoreJSON.decoder().decode(CachedBookSummary.self, from: saved) else { continue }
                    results.append(summary)
                    break
                }
            }
        }
        for summary in results {
            summaryByBook[summary.bookId] = summary
        }
        loadedSummaries = true
        return results.sorted { $0.updatedAt > $1.updatedAt }
    }

    public func removeBook(bookId: String) {
        chapterSizesByBook.removeValue(forKey: bookId)
        chapterTotalBytesByBook.removeValue(forKey: bookId)
        summaryByBook.removeValue(forKey: bookId)
        try? FileManager.default.removeItem(at: bookDirectory(bookId: bookId))
    }

    public func clearAll() {
        chapterSizesByBook.removeAll()
        chapterTotalBytesByBook.removeAll()
        summaryByBook.removeAll()
        loadedSummaries = false
        try? FileManager.default.removeItem(at: rootDir)
        try? FileManager.default.createDirectory(at: rootDir, withIntermediateDirectories: true)
        Self.excludeFromBackup(rootDir)
    }

    private static func safePathComponent(_ raw: String, avoidReserved: Bool = false) -> String {
        var safe = raw
            .replacingOccurrences(of: "/", with: "_")
            .replacingOccurrences(of: "\\", with: "_")
            .replacingOccurrences(of: "..", with: "__")
            .trimmingCharacters(in: .whitespacesAndNewlines)
        if safe.isEmpty || safe == "." || safe == ".." {
            safe = "_"
        }
        if avoidReserved && safe == "_meta" {
            safe = "_ch_meta"
        }
        return safe
    }

    private func bookDirectory(bookId: String) -> URL {
        let safe = Self.safePathComponent(bookId)
        return rootDir.appending(path: safe, directoryHint: .isDirectory)
    }

    private func chapterFileURL(bookId: String, itemId: String) -> URL {
        let safeItem = Self.safePathComponent(itemId, avoidReserved: true)
        return bookDirectory(bookId: bookId).appending(path: "\(safeItem).json")
    }

    private func updateMeta(bookId: String, title: String, author: String, cover: String, totalChapters: Int, forceScan: Bool = false) -> Bool {
        let dir = bookDirectory(bookId: bookId)
        let metaURL = dir.appending(path: "_meta.json")
        var existing: CachedBookSummary? = summaryByBook[bookId]
        if existing == nil, let data = try? Data(contentsOf: metaURL) {
            existing = try? CoreJSON.decoder().decode(CachedBookSummary.self, from: data)
        }
        let chapterCount: Int
        let bytes: Int64
        if !forceScan, let sizes = chapterSizesByBook[bookId] {
            chapterCount = sizes.count
            if let trackedBytes = chapterTotalBytesByBook[bookId] {
                bytes = trackedBytes
            } else {
                let sum = sizes.values.reduce(Int64(0), +)
                chapterTotalBytesByBook[bookId] = sum
                bytes = sum
            }
        } else {
            guard let files = try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: [.fileSizeKey]) else { return false }
            directoryScanCount &+= 1
            var sizes: [String: Int64] = [:]
            var totalBytes: Int64 = 0
            for file in files where file.lastPathComponent != "_meta.json" && file.pathExtension == "json" {
                let itemKey = String(file.lastPathComponent.dropLast(5))
                let size = Int64((try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize) ?? 0)
                sizes[itemKey] = size
                totalBytes += size
            }
            chapterSizesByBook[bookId] = sizes
            chapterTotalBytesByBook[bookId] = totalBytes
            chapterCount = sizes.count
            bytes = totalBytes
        }
        let safeCover = Self.persistableCover(cover)
        let prevCover = Self.persistableCover(existing?.cover ?? "")
        let summary = CachedBookSummary(
            bookId: bookId,
            bookTitle: title.isEmpty ? (existing?.bookTitle ?? bookId) : title,
            author: author.isEmpty ? (existing?.author ?? "") : author,
            cover: safeCover.isEmpty ? prevCover : safeCover,
            cachedChapterCount: chapterCount,
            totalChapters: max(totalChapters, existing?.totalChapters ?? 0),
            sizeBytes: bytes,
            updatedAt: Date()
        )
        return persistSummary(summary)
    }

    private func persistSummary(_ summary: CachedBookSummary) -> Bool {
        let dir = bookDirectory(bookId: summary.bookId)
        let metaURL = dir.appending(path: "_meta.json")
        do {
            try CoreJSON.encoder().encode(summary).write(to: metaURL, options: .atomic)
            try? FileManager.default.removeItem(at: dir.appending(path: ".index-pending"))
            summaryByBook[summary.bookId] = summary
            return true
        } catch { return false }
    }
}
