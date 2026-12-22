import MyDouyinKit
import SwiftUI

enum PlayerCatalogTab: String, CaseIterable, Identifiable {
    case episodes = "选集"
    case seasons = "选季与原著"
    case danmaku = "弹幕"
    var id: String { rawValue }
}

/// Unified catalog side pane / modal sheet for grouped episodes, seasons & original novel, and quick danmaku toggles.
struct PlayerCatalogPanel: View {
    @Environment(AppStore.self) private var store
    @Environment(\.dynamicTypeSize) private var dynamicTypeSize

    let session: CorePlaySession
    let detail: CoreDetail?
    let accentMode: AppleMode
    let isHongguo: Bool
    let isModalSheet: Bool
    let episodeGroupSize: Int
    let availableTabs: [PlayerCatalogTab]
    let sameWorkSeasons: [CoreMediaCard]
    let recommendedWorks: [CoreMediaCard]

    @Binding var catalogTab: PlayerCatalogTab
    @Binding var episodeGroupIndex: Int
    @Binding var showRecommends: Bool
    let onDismissModal: () -> Void

    var body: some View {
        VStack(alignment: .leading, spacing: 14) {
            if availableTabs.count > 1 {
                Picker("面板切换", selection: $catalogTab) {
                    ForEach(availableTabs) { tab in
                        let title: String = {
                            switch tab {
                            case .episodes:
                                return "选集 (\(session.episodes.count))"
                            case .seasons:
                                let count = sameWorkSeasons.count
                                if isHongguo {
                                    return count > 0 ? "选季与原著 (\(count))" : "选季与原著"
                                }
                                return count > 0 ? "相关作品 (\(count))" : "简介"
                            case .danmaku:
                                return "弹幕"
                            }
                        }()
                        Text(title).tag(tab)
                    }
                }
                .pickerStyle(.segmented)
                .padding(.horizontal, 16)
                .padding(.top, isModalSheet ? 8 : 16)
            }

            ScrollView {
                switch catalogTab {
                case .episodes:
                    groupedEpisodesSection
                case .seasons:
                    seasonsAndNovelSection
                case .danmaku:
                    danmakuQuickSection
                }
            }
            .padding(.bottom, 16)
        }
    }

    @ViewBuilder
    private var groupedEpisodesSection: some View {
        let episodes = session.episodes
        let total = episodes.count
        let needsGrouping = total > episodeGroupSize
        let groupCount = max(1, (total + episodeGroupSize - 1) / episodeGroupSize)
        let safeGroup = min(max(0, episodeGroupIndex), groupCount - 1)
        let range = needsGrouping
            ? VideoPlaybackEngine.episodeGroupSlice(totalCount: total, groupIndex: safeGroup, groupSize: episodeGroupSize)
            : 0..<total
        let slice = Array(episodes[range])
        let numericTiles = isHongguo || slice.allSatisfy { $0.title.isEmpty || $0.title.count <= 6 }

        VStack(alignment: .leading, spacing: 12) {
            if needsGrouping {
                EpisodeGroupBar(
                    totalCount: total,
                    groupSize: episodeGroupSize,
                    selectedGroup: $episodeGroupIndex,
                    accentColor: Color(hex: accentMode.darkAccentHex),
                    onAccentColor: accentMode.onAccentColor(for: .dark),
                    inactiveBackground: Color.white.opacity(0.09),
                    inactiveForeground: Color.theaterInkPrimary,
                    horizontalPadding: 16
                )
            }

            if numericTiles {
                let columns = Array(repeating: GridItem(.flexible(), spacing: 8), count: dynamicTypeSize.isAccessibilitySize ? 3 : 5)
                LazyVGrid(columns: columns, spacing: 8) {
                    ForEach(slice, id: \.stableID) { ep in
                        let current = ep.index == session.currentEpisodeIndex
                        Button {
                            if isModalSheet { onDismissModal() }
                            Task {
                                await store.playVideo(card: session.asCard, episodeIndex: ep.index, episodeId: ep.id)
                            }
                        } label: {
                            Text("\(ep.index + 1)")
                                .font(.subheadline.weight(current ? .bold : .medium).monospacedDigit())
                                .foregroundStyle(current ? accentMode.onAccentColor(for: .dark) : Color.theaterInkPrimary)
                                .frame(maxWidth: .infinity, minHeight: 44)
                                .background(
                                    current ? Color(hex: accentMode.darkAccentHex) : Color.white.opacity(0.08),
                                    in: RoundedRectangle(cornerRadius: 8, style: .continuous)
                                )
                        }
                        .buttonStyle(.plain)
                        .accessibilityLabel("第 \(ep.index + 1) 集")
                        .accessibilityAddTraits(current ? .isSelected : [])
                    }
                }
                .padding(.horizontal, 16)
            } else {
                LazyVStack(spacing: 8) {
                    ForEach(slice, id: \.stableID) { ep in
                        let current = ep.index == session.currentEpisodeIndex
                        Button {
                            if isModalSheet { onDismissModal() }
                            Task {
                                await store.playVideo(card: session.asCard, episodeIndex: ep.index, episodeId: ep.id)
                            }
                        } label: {
                            HStack(spacing: 10) {
                                Text(ep.title.isEmpty ? "第 \(ep.index + 1) 集" : ep.title)
                                    .font(.subheadline.weight(current ? .semibold : .regular))
                                    .foregroundStyle(current ? accentMode.onAccentColor(for: .dark) : Color.theaterInkPrimary)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.leading)
                                Spacer()
                                if current {
                                    Image(systemName: "waveform")
                                        .font(.caption.weight(.semibold))
                                        .foregroundStyle(accentMode.onAccentColor(for: .dark))
                                        .accessibilityHidden(true)
                                }
                            }
                            .padding(.horizontal, 12)
                            .padding(.vertical, 10)
                            .frame(minHeight: 44)
                            .background(
                                current ? Color(hex: accentMode.darkAccentHex) : Color.white.opacity(0.08),
                                in: RoundedRectangle(cornerRadius: 10, style: .continuous)
                            )
                        }
                        .buttonStyle(.plain)
                        .accessibilityAddTraits(current ? .isSelected : [])
                    }
                }
                .padding(.horizontal, 16)
            }
        }
    }

    private var seasonsAndNovelSection: some View {
        LazyVStack(alignment: .leading, spacing: 14) {
            if let desc = detail?.description, !desc.isEmpty {
                Text(desc)
                    .font(.subheadline)
                    .foregroundStyle(Color.theaterInkSecondary)
            }

            if let bookID = (detail?.card ?? session.asCard).fanqieOriginalBookID {
                Button {
                    if isModalSheet { onDismissModal() }
                    store.openFanqieOriginalNovel(bookId: bookID, title: session.title)
                } label: {
                    HStack {
                        Image(systemName: "book.closed.fill")
                            .accessibilityHidden(true)
                        Text("阅读原著小说")
                            .font(.subheadline.weight(.semibold))
                        Spacer()
                        Image(systemName: "chevron.right")
                            .accessibilityHidden(true)
                    }
                    .padding(12)
                    .frame(minHeight: 44)
                    .background(Color.orange.opacity(0.2), in: RoundedRectangle(cornerRadius: 12, style: .continuous))
                    .foregroundStyle(.orange)
                }
                .buttonStyle(.plain)
            }

            if !sameWorkSeasons.isEmpty {
                Text(isHongguo ? "同部剧 / 换季 (\(sameWorkSeasons.count))" : "相关推荐 (\(sameWorkSeasons.count))")
                    .font(.subheadline.weight(.semibold))
                    .foregroundStyle(.white)

                ForEach(sameWorkSeasons, id: \.stableKey) { item in
                    let unreleased = item.isReservationOnly
                    Button {
                        if unreleased {
                            store.showToast("这部短剧还未上线")
                            return
                        }
                        if isModalSheet { onDismissModal() }
                        Task { await store.openCardForPlayback(item) }
                    } label: {
                        HStack(spacing: 10) {
                            AsyncCoverImage(url: item.cover, source: item.source, mediaID: item.id, maxPixels: 180)
                                .frame(width: 48, height: 64)
                                .clipShape(RoundedRectangle(cornerRadius: 6, style: .continuous))
                                .opacity(unreleased ? 0.65 : 1.0)
                            VStack(alignment: .leading, spacing: 4) {
                                if !item.badge.isEmpty {
                                    Text(item.badge)
                                        .font(.caption2.weight(.semibold))
                                        .foregroundStyle(unreleased ? Color.theaterInkPrimary : accentMode.onAccentColor(for: .dark))
                                        .padding(.horizontal, 6)
                                        .padding(.vertical, 2)
                                        .background(
                                            unreleased ? Color.white.opacity(0.14) : Color(hex: accentMode.darkAccentHex),
                                            in: Capsule()
                                        )
                                }
                                Text(item.title)
                                    .font(.subheadline.weight(.medium))
                                    .foregroundStyle(unreleased ? Color.theaterInkSecondary : .white)
                                    .lineLimit(2)
                                    .multilineTextAlignment(.leading)
                                let meta = item.totalEpisodes > 0 ? "共 \(item.totalEpisodes) 集" : item.subtitle
                                if !meta.isEmpty {
                                    Text(meta)
                                        .font(.caption)
                                        .foregroundStyle(Color.theaterInkSecondary)
                                        .lineLimit(1)
                                }
                            }
                            Spacer()
                        }
                        .padding(8)
                        .background(.white.opacity(unreleased ? 0.03 : 0.06), in: RoundedRectangle(cornerRadius: 10, style: .continuous))
                    }
                    .buttonStyle(.plain)
                }
            } else if isHongguo && detail != nil {
                Text("当前剧集暂无其他季或同原著版本")
                    .font(.caption)
                    .foregroundStyle(Color.theaterInkSecondary)
            }

            if !recommendedWorks.isEmpty {
                DisclosureGroup("查看同类猜你喜欢 (\(recommendedWorks.count))", isExpanded: $showRecommends) {
                    VStack(spacing: 8) {
                        ForEach(recommendedWorks.prefix(12), id: \.stableKey) { item in
                            Button {
                                if isModalSheet { onDismissModal() }
                                Task { await store.openCardForPlayback(item) }
                            } label: {
                                HStack {
                                    Text(item.title)
                                        .font(.caption)
                                        .foregroundStyle(Color.theaterInkPrimary)
                                        .lineLimit(1)
                                    Spacer()
                                }
                                .padding(10)
                                .frame(minHeight: PlatformMetrics.minTouchTarget)
                                .contentShape(RoundedRectangle(cornerRadius: 8, style: .continuous))
                                .background(.white.opacity(0.05), in: RoundedRectangle(cornerRadius: 8, style: .continuous))
                            }
                            .buttonStyle(.plain)
                        }
                    }
                    .padding(.top, 8)
                }
                .foregroundStyle(Color.theaterInkSecondary)
            }
        }
        .padding(.horizontal, 16)
    }

    private var danmakuQuickSection: some View {
        VStack(alignment: .leading, spacing: 14) {
            Toggle("开启弹幕", isOn: Binding(
                get: { store.preferences.danmaku.enabled },
                set: { store.preferences.danmaku.enabled = $0 }
            ))
            .foregroundStyle(.white)

            Toggle("屏蔽顶部 / 底部弹幕", isOn: Binding(
                get: { store.preferences.danmaku.blockTopBottom },
                set: { store.preferences.danmaku.blockTopBottom = $0 }
            ))
            .foregroundStyle(.white)

            Toggle("屏蔽彩色弹幕", isOn: Binding(
                get: { store.preferences.danmaku.blockColored },
                set: { store.preferences.danmaku.blockColored = $0 }
            ))
            .foregroundStyle(.white)
        }
        .padding(.horizontal, 16)
    }
}
