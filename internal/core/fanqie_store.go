//go:build !tvcore

package core

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"

	"douyin/internal/fq"
)

func (f *fanqieMode) bookstore(ctx context.Context, q FeedQuery) (FeedPage, error) {
	var out FeedPage
	page := max(0, adaptAtoi(q.Cursor))
	var cursorPrefix string
	var b *fq.RankBoard
	var err error
	switch q.Channel {
	case "hot":
		b, err = f.svc.TopBookList(ctx, 20, page)
	case "publication":
		b, err = f.svc.PublicationList(ctx, page, 20)
	case "category":
		number := func(key string, fallback int) int {
			n, e := strconv.Atoi(q.Filter.Get(key))
			if e != nil {
				return fallback
			}
			return n
		}
		gender := number("gender", -1)
		if q.Filter.Get("category") == "" {
			opts, e := f.svc.CategoryList(ctx, strconv.Itoa(gender))
			if e != nil {
				return out, e
			}
			group := FilterGroup{Key: "category", Label: "分类", Options: []FilterOption{{Label: "全部", Value: "-1"}}}
			for _, opt := range opts {
				group.Options = append(group.Options, FilterOption{Value: opt.Value, Label: opt.Name})
			}
			out.Filters = []FilterGroup{group}
			return out, nil
		}
		category, status, words, order := number("category", -1), number("status", -1), number("words", -1), number("sort", 0)
		// Pin pagination to the source of page one. An app offset cannot be
		// converted to a web page number without dropping or repeating books.
		raw, appCursor := strings.CutPrefix(q.Cursor, "app:")
		if q.Cursor != "" {
			page, err = strconv.Atoi(raw)
			if err != nil || page < 0 || (appCursor && page == 0) {
				return out, errBadRequest("无效的分类翻页位置")
			}
		}
		if appCursor && words != -1 {
			return out, errBadRequest("分类筛选条件已更改")
		}
		if appCursor || (q.Cursor == "" && category > 0 && words == -1 && (order == 0 || order == 1)) {
			b, err = f.svc.AppLibraryPage(ctx, page, gender, category, status, order)
			if ctx.Err() != nil {
				return out, ctx.Err()
			}
			if appCursor || (err == nil && len(b.Items) > 0) {
				cursorPrefix = "app:"
				break
			}
		}
		b, err = f.svc.LibraryPage(ctx, page, gender, category, status, words, order)
	case "charts":
		ranks, e := f.svc.WebChart(ctx, q.Filter.Get("board"))
		if e != nil {
			return out, e
		}
		if q.Filter.Get("board") == "" {
			for _, kind := range []int{1, 2} {
				group := FilterGroup{Key: strconv.Itoa(kind), Label: map[int]string{1: "男频", 2: "女频"}[kind]}
				for _, cat := range ranks.Categories {
					if cat.Type == kind && cat.Name != "" && !fq.HasPUA(cat.Name) {
						group.Options = append(group.Options, FilterOption{Value: cat.ID, Label: cat.Name})
					}
				}
				if len(group.Options) > 0 {
					out.Filters = append(out.Filters, group)
				}
			}
		}
		if len(ranks.Boards) == 0 {
			return out, nil
		}
		b = &ranks.Boards[0]
	}
	if err != nil {
		return out, err
	}
	if b == nil {
		return out, nil
	}
	// Only resolve IDs still unreadable after the batch metadata request.
	rows := b.Items
	var wg sync.WaitGroup
	for i := range rows {
		if !fq.HasPUA(rows[i].Title) && !fq.HasPUA(rows[i].Author) {
			continue
		}
		catalogPart(ctx, &wg, func() {
			detail, e := f.book(ctx, rows[i].BookID)
			if e == nil {
				rows[i] = detail.BookSummary
			}
		})
	}
	wg.Wait()
	clean := make([]fq.BookSummary, 0, len(rows))
	for _, row := range rows {
		if row.Title != "" && !fq.HasPUA(row.Title) {
			if fq.HasPUA(row.Author) {
				row.Author = ""
			}
			if fq.HasPUA(row.Category) {
				row.Category = ""
			}
			clean = append(clean, row)
		}
	}
	if len(rows) > 0 && len(clean) == 0 {
		return out, fmt.Errorf("书目暂时无法解析，请稍后重试")
	}
	out.Items = f.bookCards(clean)
	if b.HasMore && b.NextOffset > page && len(out.Items) > 0 {
		out.HasMore = true
		out.NextCursor = cursorPrefix + strconv.Itoa(b.NextOffset)
	}
	return out, nil
}

func (f *fanqieMode) Comments(ctx context.Context, id, cursor string) (CommentPage, error) {
	return f.reviews(ctx, id, "", "", cursor, fq.CommentSortHot)
}

func (f *fanqieMode) reviews(ctx context.Context, book, item, paragraph, cursor string, sort int) (CommentPage, error) {
	var p fq.CommentPage
	var err error
	switch {
	case item == "":
		p, err = f.svc.BookComments(ctx, book, cursor, sort)
	case paragraph != "":
		index, e := strconv.Atoi(paragraph)
		if e != nil || index < 0 {
			return CommentPage{}, errBadRequest("段落序号无效")
		}
		p, err = f.svc.ParagraphComments(ctx, book, item, index, cursor, sort)
	default:
		p, err = f.svc.ChapterComments(ctx, book, item, cursor, sort)
	}
	if err != nil {
		return CommentPage{}, fmt.Errorf("暂时无法获取番茄评论，请稍后重试")
	}
	out := CommentPage{Total: p.Total, NextCursor: p.Cursor, HasMore: p.HasMore}
	for _, v := range p.Items {
		c := Comment{ID: v.ID, Author: v.Author, Text: v.Text, Avatar: v.AvatarURL, Score: v.Score, LikeCount: v.Likes, ReplyCount: v.ReplyCount, Liked: v.UserDigg}
		if !v.CreatedAt.IsZero() {
			c.TimeText = v.CreatedAt.Format("2006-01-02")
		}
		out.Items = append(out.Items, c)
	}
	return out, nil
}

// fqBookmarks uses the same per-book store as the desktop reader.
func (c *Core) fqBookmarks(r *http.Request) (any, error) {
	f, err := c.fanqie()
	if err != nil {
		return nil, err
	}
	book := r.URL.Query().Get("book")
	if book == "" {
		return nil, errBadRequest("缺少书籍 ID")
	}
	list := func() []fq.Bookmark { return f.svc.ListBookmarks(fq.BuiltinSourceID, book) }
	switch r.Method {
	case http.MethodPost:
		var mark fq.Bookmark
		if err := decodeBody(r, &mark); err != nil {
			return nil, err
		}
		if mark.ItemID == "" || mark.ParagraphIndex < 0 {
			return nil, errBadRequest("书签位置无效")
		}
		_, err = f.svc.AddBookmark(fq.Bookmark{SourceID: fq.BuiltinSourceID, BookID: book, ItemID: mark.ItemID, ParagraphIndex: mark.ParagraphIndex, ChapterTitle: mark.ChapterTitle, Snippet: mark.Snippet})
	case http.MethodDelete:
		for _, v := range list() {
			if v.ID == r.URL.Query().Get("id") {
				err = f.svc.DeleteBookmark(v.ID)
				break
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"items": list()}, nil
}
