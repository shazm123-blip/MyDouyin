//go:build !tvcore

package core

import (
	"context"
	"path/filepath"

	"douyin/internal/fq"
)

func (h *hongguoMode) hydrateFanqieVideoFavorites(ctx context.Context, fqSvc *fq.Service, favs []fq.CloudVideoFavorite) []fq.CloudVideoFavorite {
	if len(favs) == 0 || fqSvc == nil || h.svc == nil {
		return favs
	}
	var missing []string
	for _, vf := range favs {
		if vf.SeriesID != "" && (vf.Title == "" || vf.CoverURL == "" || vf.EpisodeCount == 0) {
			missing = append(missing, vf.SeriesID)
		}
	}
	if len(missing) == 0 {
		return favs
	}
	const batchSize = 20
	var patches []fq.CloudVideoFavorite
	for i := 0; i < len(missing); i += batchSize {
		end := min(i+batchSize, len(missing))
		seriesList, err := h.svc.GetSeriesBatch(ctx, missing[i:end])
		if err != nil {
			continue
		}
		for _, s := range seriesList {
			if s.ID == "" {
				continue
			}
			patches = append(patches, fq.CloudVideoFavorite{
				SeriesID:     s.ID,
				Title:        s.Title,
				CoverURL:     s.CoverURL,
				Abstract:     s.Abstract,
				EpisodeCount: s.EpisodeCount,
				ContentType:  s.ContentType,
			})
		}
	}
	if len(patches) == 0 {
		return favs
	}
	if fqSvc.HydrateVideoFavorites(patches) > 0 {
		return fqSvc.ListVideoFavorites()
	}
	return favs
}

func (h *hongguoMode) fanqiePeer() *fanqieMode {
	if a := h.e.loadedPeerMode(ModeFanqie); a != nil {
		fm, _ := a.(*fanqieMode)
		return fm
	}
	if h.e.profileDir == "" {
		return nil
	}
	fqDir := filepath.Join(h.e.profileDir, "fanqie")
	if !hgPathExists(filepath.Join(fqDir, "fanqie-shelf.json")) && !hgPathExists(filepath.Join(fqDir, "fanqie-session.json")) {
		return nil
	}
	a, err := h.e.peerMode(ModeFanqie)
	if err != nil {
		return nil
	}
	fm, _ := a.(*fanqieMode)
	return fm
}

func (h *hongguoMode) loadFanqieVideoFavorites(ctx context.Context) []hgFanqieFav {
	fm := h.fanqiePeer()
	if fm == nil {
		return nil
	}
	favs := fm.videoFavoritesForMerge(ctx)
	if len(favs) == 0 {
		return nil
	}
	favs = h.hydrateFanqieVideoFavorites(ctx, fm.svc, favs)
	out := make([]hgFanqieFav, 0, len(favs))
	for _, vf := range favs {
		out = append(out, hgFanqieFav{
			SeriesID:     vf.SeriesID,
			Title:        vf.Title,
			CoverURL:     vf.CoverURL,
			EpisodeCount: vf.EpisodeCount,
			ContentType:  vf.ContentType,
			UpdatedAt:    vf.UpdatedAt,
			CollectedAt:  vf.CollectedAt,
		})
	}
	return out
}

func (h *hongguoMode) syncFanqiePeerShelf(ctx context.Context) {
	if fm := h.fanqiePeer(); fm != nil && fm.Auth(ctx).SignedIn {
		fm.syncCloudShelf(ctx, true)
	}
}
