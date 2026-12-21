public extension CorePlaySession {
    /// Providers can return a slice of an album with non-contiguous indices.
    /// Resolve the current entry before stepping through the displayed order.
    var episodePosition: Int? {
        guard currentEpisodeIndex >= 0 else { return nil }
        if episodes.indices.contains(currentEpisodeIndex), episodes[currentEpisodeIndex].index == currentEpisodeIndex {
            return currentEpisodeIndex
        }
        return episodes.firstIndex { $0.index == currentEpisodeIndex }
    }

    var previousEpisode: CoreEpisode? {
        guard let position = episodePosition, position > 0 else { return nil }
        return episodes[position - 1]
    }

    var nextEpisode: CoreEpisode? {
        guard let position = episodePosition, position + 1 < episodes.count else { return nil }
        return episodes[position + 1]
    }
}

/// Command Center and its handlers must agree about which player owns the queue.
struct RemoteTrackControls: Equatable {
    enum Source { case video, audio, reading, none }
    let source: Source
    let previous: Bool
    let next: Bool
}
