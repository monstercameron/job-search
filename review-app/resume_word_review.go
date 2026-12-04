package main

import (
	"context"
	"errors"
	"fmt"
)

// The desktop can supply a paginator. Other hosts use the geometry of the
// same paragraphs that they write. A page count is recorded only if measured.
type wordPaginator func(context.Context, [][]byte) ([]int, error)

var desktopWordPaginator wordPaginator

type reviewedWordLayout struct {
	CompactHeadings bool    `json:"compact_headings,omitempty"`
	BodyPoints      float64 `json:"body_points"`
	Pages           int     `json:"rendered_pages,omitempty"`
}

var errWordSpill = errors.New("the Word résumé needs more than one page")

func reviewedWord(ctx context.Context, text, title, author string, paginate wordPaginator) ([]byte, reviewedWordLayout, error) {
	if err := ctx.Err(); err != nil {
		return nil, reviewedWordLayout{}, err
	}
	plans := wordPlans(text)
	if paginate != nil {
		candidates := make([][]byte, 0, len(plans))
		for _, plan := range plans {
			file, err := encodeResumeWord(plan.paragraphs, title, author)
			if err != nil {
				return nil, reviewedWordLayout{}, err
			}
			candidates = append(candidates, file)
		}
		counts, err := paginate(ctx, candidates)
		if ctx.Err() != nil {
			return nil, reviewedWordLayout{}, ctx.Err()
		}
		if err == nil && len(counts) > 0 && len(counts) <= len(candidates) {
			for i, count := range counts {
				if count == 1 {
					return candidates[i], reviewedWordLayout{BodyPoints: plans[i].bodyPoints, Pages: 1, CompactHeadings: plans[i].compactHeadings}, nil
				}
			}
			if len(counts) == len(candidates) && counts[len(counts)-1] > 1 {
				return nil, reviewedWordLayout{}, fmt.Errorf("%w. Microsoft Word rendered %d pages at 10 pt. Shorten a lower-priority bullet or remove repeated evidence.", errWordSpill, counts[len(counts)-1])
			}
		}
	}
	plan := estimatedWordPlan(plans)
	if plan.excessLines > 0 {
		return nil, reviewedWordLayout{}, fmt.Errorf("%w. The layout estimate exceeds one page by about %d body line(s) at 10 pt. Shorten lower-priority evidence.", errWordSpill, plan.excessLines)
	}
	file, err := encodeResumeWord(plan.paragraphs, title, author)
	return file, reviewedWordLayout{BodyPoints: plan.bodyPoints, CompactHeadings: plan.compactHeadings}, err
}
