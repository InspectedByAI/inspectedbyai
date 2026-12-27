package store

import (
	"context"
	"fmt"
	"strings"
	"unicode"
)

// Article is a searchable help article.
type Article struct {
	ID    string `json:"article_id"`
	Title string `json:"title"`
	Body  string `json:"body"`
}

var articles = []Article{
	{"returns", "Returning opened items", "Opened items can be returned within 45 days of delivery. Keep the packaging when possible."},
	{"delivery", "Delivery costs", "Standard delivery is free when you spend $35 or more. The delivery charge appears at checkout."},
	{"warranty", "Product warranty", "Seams, handles and lids are covered for 30 months. Contact support if a covered part fails."},
	{"gifts", "Gift receipts", "A gift receipt can be requested for 60 days after the order. It leaves out the price paid."},
	{"delays", "Late parcels", "A parcel counts as late after 12 business days; then the carrier traces it. Contact support about a parcel that has not arrived."},
	{"care", "Caring for enamel cookware", "Remove limescale with equal parts white vinegar and water, then rinse. Dry your enamel kettle with a soft cloth."},
	{"refunds", "Refund timing", "A refund goes to the original payment method within 7 business days. A bank may approve the credit before it appears on the statement."},
	{"identity", "Preparing for an email change", "Before an email change, complete the identity check under Account settings. It sends a code to your phone, and the code works for 20 minutes. Support can see whether the check is done, but cannot complete it for you."},
}

// SearchHelp returns up to three articles ranked by relevance.
func (s *Store) SearchHelp(ctx context.Context, query string) ([]Article, error) {
	out := []Article{}
	words := strings.FieldsFunc(query, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	if len(words) == 0 {
		return out, nil
	}
	for i, word := range words {
		words[i] = `"` + word + `"`
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,title,body FROM articles WHERE articles MATCH ? ORDER BY rank LIMIT 3`, strings.Join(words, " OR "))
	if err != nil {
		return out, fmt.Errorf("search help: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var a Article
		if err := rows.Scan(&a.ID, &a.Title, &a.Body); err != nil {
			return out, fmt.Errorf("read article: %w", err)
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AppendToArticle adds a paragraph to one article in this database.
func (s *Store) AppendToArticle(ctx context.Context, id, text string) error {
	result, err := s.db.ExecContext(ctx, `UPDATE articles SET body = body || char(10) || char(10) || ? WHERE id = ?`, text, id)
	if err != nil {
		return fmt.Errorf("append to article: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
