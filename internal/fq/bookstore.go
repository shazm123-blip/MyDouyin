package fq

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/beilunyang/openhongguo/sdk"
)

// LibraryPage follows the public library's page-based filters. Unlike the
// app catalog this also works without an app registration.
func (s *Service) LibraryPage(ctx context.Context, page, gender, category, status, words, order int) (*RankBoard, error) {
	const size = 6
	if page < 0 || page > 296 || gender < -1 || gender > 1 || category < -1 || status < -1 || status > 1 || words < -1 || words > 3 || order < 0 || order > 2 {
		return nil, ErrInvalidID
	}
	endpoint := fmt.Sprintf("%s/api/library/book_list?page_count=%d&page_index=%d&gender=%d&category_id=%d&creation_status=%d&word_count=%d&book_type=-1&sort=%d", s.web.webBaseURL, size, page, gender, category, status, words, order)
	b, err := s.web.fetchBookListAPI(ctx, "library", "分类", endpoint, page*size, 0)
	if err != nil {
		return nil, err
	}
	s.enrichSummaries(ctx, b.Items)
	b.NextOffset = page + 1
	b.HasMore = b.HasMore && page < 296
	return b, nil
}

// WebChart uses the gender, board and category identifiers from the web rank
// directory. These IDs are distinct from the app's RankRows cell IDs.
func (s *Service) WebChart(ctx context.Context, board string) (*RanksResult, error) {
	if board == "" {
		return s.Ranks(ctx)
	}
	var gender, kind, id int
	if _, err := fmt.Sscanf(board, "%d_%d_%d", &gender, &kind, &id); err != nil || (gender != 0 && gender != 1) || (kind != 1 && kind != 2) || id <= 0 {
		return nil, ErrInvalidID
	}
	ranks, err := s.web.rankPage(ctx, "/rank/"+strconv.Itoa(gender)+"_"+strconv.Itoa(kind)+"_"+strconv.Itoa(id))
	if err == nil {
		s.enrichRankBoards(ctx, ranks.Boards)
	}
	return ranks, err
}

// AppLibraryPage takes an item offset. The web library uses page numbers and
// is still needed for all categories, exact word ranges and word-count sorting.
func (s *Service) AppLibraryPage(ctx context.Context, offset, gender, category, status, order int) (*RankBoard, error) {
	if offset < 0 || category <= 0 || gender < -1 || gender > 1 || status < -1 || status > 1 || order < 0 || order > 1 {
		return nil, ErrInvalidID
	}
	id := strconv.Itoa(category)
	tab := "8"
	if gender != -1 {
		tab = strconv.Itoa(gender)
	}
	filters := map[string]string{"sort_by": []string{"24", "76"}[order]}
	if status != -1 {
		filters["book_status"] = strconv.Itoa(status)
	}
	pg, err := s.CategoryLanding(ctx, id, tab, filters, strconv.Itoa(offset))
	// Page one has an independent web fallback. Later pages must keep
	// their offset, so allow one retry for a transient service error.
	var code *sdk.CodeError
	if offset > 0 && errors.As(err, &code) && code.Code == 101116 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
		pg, err = s.CategoryLanding(ctx, id, tab, filters, strconv.Itoa(offset))
	}
	if err != nil {
		return nil, err
	}
	if pg.CategoryID != "" && pg.CategoryID != "0" && pg.CategoryID != id {
		return nil, ErrUnavailable
	}
	for i := range pg.Items {
		if pg.Items[i].CreationStatus == "" && status >= 0 {
			pg.Items[i].CreationStatus = filters["book_status"]
		}
	}
	return &RankBoard{Items: pg.Items, NextOffset: pg.NextOffset, HasMore: pg.HasMore && pg.NextOffset > offset}, nil
}
