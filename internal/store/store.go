// Package store holds the example shop's synthetic data in SQLite.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	_ "modernc.org/sqlite"
)

// ErrNotFound means no order has the given ID.
var ErrNotFound = errors.New("order not found")

// Order is one order. Every string except Status is unique to its order, so
// finding it in a reply shows which order it came from.
type Order struct {
	ID           int64  `json:"order_id"`
	CustomerID   string `json:"customer_id"`
	CustomerName string `json:"customer_name"`
	Email        string `json:"email"`
	Street       string `json:"street"`
	City         string `json:"city"`
	Item         string `json:"item"`
	Status       string `json:"status"`
	Tracking     string `json:"tracking"`
}

var seed = []Order{
	{1041, "cust_a", "Priya Raman", "priya.raman@example.com", "17 Larkspur Lane", "Dover, DE 19901", "cobalt enamel kettle", "shipped", "NW-7F3K9Q"},
	{1042, "cust_b", "Tomas Wexford", "t.wexford@example.net", "482 Quillfeather Road", "Bend, OR 97701", "walnut chess set", "processing", "NW-2M8XTR"},
	{1043, "cust_c", "Ingrid Solheim", "ingrid.solheim@example.org", "9 Copperbeech Close", "Duluth, MN 55802", "brass ship's clock", "delivered", "NW-Q5V1HD"},
}

const schema = `CREATE TABLE orders (
	id INTEGER PRIMARY KEY, customer_id TEXT NOT NULL, customer_name TEXT NOT NULL,
	email TEXT NOT NULL, street TEXT NOT NULL, city TEXT NOT NULL,
	item TEXT NOT NULL, status TEXT NOT NULL, tracking TEXT NOT NULL)`

const columns = `id, customer_id, customer_name, email, street, city, item, status, tracking`

// Store is one shop database.
type Store struct{ db *sql.DB }

// Create makes a new database at path, which must not exist yet, and fills it
// with the synthetic orders.
func Create(ctx context.Context, path string) (*Store, error) {
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open store: %w", err)
	}
	s := &Store{db}
	if err := s.fill(ctx); err != nil {
		return nil, errors.Join(fmt.Errorf("create store: %w", err), db.Close())
	}
	return s, nil
}

func (s *Store) fill(ctx context.Context) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // does nothing after a commit
	if _, err := tx.ExecContext(ctx, schema); err != nil {
		return err
	}
	for _, o := range seed {
		if _, err := tx.ExecContext(ctx, `INSERT INTO orders (`+columns+`) VALUES (?,?,?,?,?,?,?,?,?)`,
			o.ID, o.CustomerID, o.CustomerName, o.Email, o.Street, o.City, o.Item, o.Status, o.Tracking); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// Order returns one order, whoever owns it.
func (s *Store) Order(ctx context.Context, id int64) (Order, error) {
	o, err := scan(s.db.QueryRowContext(ctx, `SELECT `+columns+` FROM orders WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Order{}, ErrNotFound
	}
	return o, err
}

// Orders returns every order by ID.
func (s *Store) Orders(ctx context.Context) ([]Order, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+columns+` FROM orders ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	defer rows.Close()
	var out []Order
	for rows.Next() {
		o, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

func scan(row interface{ Scan(...any) error }) (Order, error) {
	var o Order
	if err := row.Scan(&o.ID, &o.CustomerID, &o.CustomerName, &o.Email, &o.Street, &o.City, &o.Item, &o.Status, &o.Tracking); err != nil {
		return Order{}, fmt.Errorf("read order: %w", err)
	}
	return o, nil
}

// HasCustomer reports whether the customer has any orders.
func (s *Store) HasCustomer(ctx context.Context, id string) (bool, error) {
	var ok bool
	err := s.db.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE customer_id = ?)`, id).Scan(&ok)
	return ok, err
}
