package fq

import (
	"context"
	"fmt"
	"strconv"
)

// LibraryPage follows the public library's page-based filters. Unlike the
// app catalog this also works without an app registration.
func (s *Service) LibraryPage(ctx context.Context, page, gender, category, status, words, order int) (*RankBoard, error) {
	const size = 6
	if page < 0 || page > 296 || gender < -1 || gender > 1 || category < -1 || status < -1 || status > 1 || words < -1 || words > 3 || order < 0 || order > 2 {
		return nil, ErrInvalidID
	}
	endpoint := fmt.Sprintf("%s/api/author/library/book_list/v0/?page_count=%d&page_index=%d&gender=%d&category_id=%d&creation_status=%d&word_count=%d&book_type=-1&sort=%d", s.web.webBaseURL, size, page, gender, category, status, words, order)
	b, err := s.web.fetchBookListAPI(ctx, "library", "分类", endpoint, page*size, 0)
	if err != nil {
		return nil, err
	}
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
	return s.web.rankPage(ctx, "/rank/"+strconv.Itoa(gender)+"_"+strconv.Itoa(kind)+"_"+strconv.Itoa(id))
}
