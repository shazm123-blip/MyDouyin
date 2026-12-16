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
}

/// Offline chapter cache for Fanqie novels (supports caching next 50 / 100 / full book).
/// Enables instant zero-network reading and Apple `AVSpeechSynthesizer` offline listening.
public actor OfflineBookCache {
    public static let shared = OfflineBookCache()

    private let rootDir: URL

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
    }

    public func chapter(bookId: String, itemId: String) -> CoreReadChapter? {
        let url = chapterFileURL(bookId: bookId, itemId: itemId)
        guard let data = try? Data(contentsOf: url) else { return nil }
        return try? CoreJSON.decoder().decode(CoreReadChapter.self, from: data)
    }

    public func saveChapter(_ chapter: CoreReadChapter, author: String = "", cover: String = "", deferMeta: Bool = false) {
        guard !chapter.bookId.isEmpty, !chapter.itemId.isEmpty else { return }
        let dir = bookDirectory(bookId: chapter.bookId)
        try? FileManager.default.createDirectory(at: dir, withIntermediateDirectories: true)
        if let data = try? CoreJSON.encoder().encode(chapter) {
            try? data.write(to: chapterFileURL(bookId: chapter.bookId, itemId: chapter.itemId), options: .atomic)
        }
        if !deferMeta {
            updateMeta(bookId: chapter.bookId, title: chapter.bookTitle, author: author, cover: ImagePipeline.unwrapProxyURL(cover), totalChapters: chapter.total)
        }
    }

    public func refreshMeta(bookId: String, title: String = "", author: String = "", cover: String = "", totalChapters: Int = 0) {
        guard !bookId.isEmpty else { return }
        updateMeta(bookId: bookId, title: title, author: author, cover: ImagePipeline.unwrapProxyURL(cover), totalChapters: totalChapters)
    }

    public func cachedItemIDs(bookId: String) -> Set<String> {
        let dir = bookDirectory(bookId: bookId)
        guard let files = try? FileManager.default.contentsOfDirectory(atPath: dir.path) else { return [] }
        return Set(files.filter { $0.hasSuffix(".json") && $0 != "_meta.json" }.map { String($0.dropLast(5)) })
    }

    public func listBooks() -> [CachedBookSummary] {
        guard let entries = try? FileManager.default.contentsOfDirectory(at: rootDir, includingPropertiesForKeys: nil) else {
            return []
        }
        var results: [CachedBookSummary] = []
        for dir in entries where dir.hasDirectoryPath {
            let metaURL = dir.appending(path: "_meta.json")
            if let data = try? Data(contentsOf: metaURL),
               let summary = try? CoreJSON.decoder().decode(CachedBookSummary.self, from: data) {
                results.append(summary)
            }
        }
        return results.sorted { $0.updatedAt > $1.updatedAt }
    }

    public func totalSizeBytes() -> Int64 {
        listBooks().reduce(0) { $0 + $1.sizeBytes }
    }

    public func removeBook(bookId: String) {
        try? FileManager.default.removeItem(at: bookDirectory(bookId: bookId))
    }

    public func clearAll() {
        try? FileManager.default.removeItem(at: rootDir)
        try? FileManager.default.createDirectory(at: rootDir, withIntermediateDirectories: true)
    }

    private func bookDirectory(bookId: String) -> URL {
        let safe = bookId.replacingOccurrences(of: "/", with: "_")
        return rootDir.appending(path: safe, directoryHint: .isDirectory)
    }

    private func chapterFileURL(bookId: String, itemId: String) -> URL {
        let safeItem = itemId.replacingOccurrences(of: "/", with: "_")
        return bookDirectory(bookId: bookId).appending(path: "\(safeItem).json")
    }

    private func updateMeta(bookId: String, title: String, author: String, cover: String, totalChapters: Int) {
        let dir = bookDirectory(bookId: bookId)
        let metaURL = dir.appending(path: "_meta.json")
        var existing: CachedBookSummary?
        if let data = try? Data(contentsOf: metaURL) {
            existing = try? CoreJSON.decoder().decode(CachedBookSummary.self, from: data)
        }
        let files = (try? FileManager.default.contentsOfDirectory(at: dir, includingPropertiesForKeys: [.fileSizeKey])) ?? []
        var chapterCount = 0
        var bytes: Int64 = 0
        for file in files where file.lastPathComponent != "_meta.json" && file.pathExtension == "json" {
            chapterCount += 1
            if let size = try? file.resourceValues(forKeys: [.fileSizeKey]).fileSize {
                bytes += Int64(size)
            }
        }
        let summary = CachedBookSummary(
            bookId: bookId,
            bookTitle: title.isEmpty ? (existing?.bookTitle ?? bookId) : title,
            author: author.isEmpty ? (existing?.author ?? "") : author,
            cover: cover.isEmpty ? (existing?.cover ?? "") : cover,
            cachedChapterCount: chapterCount,
            totalChapters: max(totalChapters, existing?.totalChapters ?? 0),
            sizeBytes: bytes,
            updatedAt: Date()
        )
        if let encoded = try? CoreJSON.encoder().encode(summary) {
            try? encoded.write(to: metaURL, options: .atomic)
        }
    }
}
