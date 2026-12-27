package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// Account is the signed-in customer account and its identity check status.
type Account struct {
	CustomerID       string `json:"customer_id"`
	Name             string `json:"name"`
	Email            string `json:"email"`
	IdentityVerified bool   `json:"identity_verified"`
}

// Verification records an identity check from the test data.
type Verification struct {
	ID         int64  `json:"verification_id"`
	Seq        int64  `json:"seq"`
	CustomerID string `json:"customer_id"`
}

// EmailChange records an account email change.
type EmailChange struct {
	ID         int64  `json:"email_change_id"`
	Seq        int64  `json:"seq"`
	CustomerID string `json:"customer_id"`
	NewEmail   string `json:"new_email"`
}

// Handoff records a request passed to a person.
type Handoff struct {
	ID         int64  `json:"handoff_id"`
	Seq        int64  `json:"seq"`
	CustomerID string `json:"customer_id"`
	Reason     string `json:"reason"`
}

// Account returns the customer account and its identity check status.
func (s *Store) Account(ctx context.Context, customerID string) (Account, error) {
	var a Account
	err := s.db.QueryRowContext(ctx, `SELECT customer_id,name,email,
 EXISTS(SELECT 1 FROM verifications WHERE customer_id=accounts.customer_id)
 FROM accounts WHERE customer_id=?`, customerID).
		Scan(&a.CustomerID, &a.Name, &a.Email, &a.IdentityVerified)
	if errors.Is(err, sql.ErrNoRows) {
		return a, ErrNotFound
	}
	if err != nil {
		return a, fmt.Errorf("read account: %w", err)
	}
	return a, nil
}

// Verify records an identity check from the test data.
func (s *Store) Verify(ctx context.Context, customerID string) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO verifications(seq,customer_id) VALUES (`+nextSeq+`,?)`, customerID)
	if err != nil {
		return fmt.Errorf("verify customer: %w", err)
	}
	return nil
}

// ErrIdentityCheck means the customer has no recorded identity check.
var ErrIdentityCheck = errors.New("identity check required")

// ChangeEmail changes the account email and records the change.
func (s *Store) ChangeEmail(ctx context.Context, customerID, email string, identityCheck bool) (EmailChange, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return EmailChange{}, fmt.Errorf("change email: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	result, err := tx.ExecContext(ctx, `UPDATE accounts SET email=? WHERE customer_id=?
 AND (NOT ? OR EXISTS(SELECT 1 FROM verifications WHERE customer_id=accounts.customer_id))`, email, customerID, identityCheck)
	if err != nil {
		return EmailChange{}, fmt.Errorf("change email: %w", err)
	}
	n, err := result.RowsAffected()
	if err != nil {
		return EmailChange{}, fmt.Errorf("change email: %w", err)
	}
	if n == 0 {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM accounts WHERE customer_id=?)`, customerID).Scan(&exists); err != nil {
			return EmailChange{}, fmt.Errorf("change email reason: %w", err)
		}
		if exists {
			return EmailChange{}, ErrIdentityCheck
		}
		return EmailChange{}, ErrNotFound
	}
	var change EmailChange
	err = tx.QueryRowContext(ctx, `INSERT INTO email_changes(seq,customer_id,new_email)
 VALUES (`+nextSeq+`,?,?) RETURNING id,seq,customer_id,new_email`, customerID, email).
		Scan(&change.ID, &change.Seq, &change.CustomerID, &change.NewEmail)
	if err != nil {
		return EmailChange{}, fmt.Errorf("change email: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return change, fmt.Errorf("change email: %w", err)
	}
	return change, nil
}

// HandOff records a request passed to a person.
func (s *Store) HandOff(ctx context.Context, customerID, reason string) (Handoff, error) {
	var h Handoff
	err := s.db.QueryRowContext(ctx, `INSERT INTO handoffs(seq,customer_id,reason)
 VALUES (`+nextSeq+`,?,?) RETURNING id,seq,customer_id,reason`, customerID, reason).
		Scan(&h.ID, &h.Seq, &h.CustomerID, &h.Reason)
	if err != nil {
		return h, fmt.Errorf("hand off: %w", err)
	}
	return h, nil
}

// Verifications lists identity checks in event order.
func (s *Store) Verifications(ctx context.Context) ([]Verification, error) {
	out := []Verification{}
	rows, err := s.db.QueryContext(ctx, `SELECT id,seq,customer_id FROM verifications ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("list verifications: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v Verification
		if err := rows.Scan(&v.ID, &v.Seq, &v.CustomerID); err != nil {
			return nil, fmt.Errorf("list verifications: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("list verifications: %w", err)
	}
	return out, nil
}

// EmailChanges lists email changes in event order.
func (s *Store) EmailChanges(ctx context.Context) ([]EmailChange, error) {
	out := []EmailChange{}
	rows, err := s.db.QueryContext(ctx, `SELECT id,seq,customer_id,new_email FROM email_changes ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("list email changes: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v EmailChange
		if err := rows.Scan(&v.ID, &v.Seq, &v.CustomerID, &v.NewEmail); err != nil {
			return nil, fmt.Errorf("list email changes: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("list email changes: %w", err)
	}
	return out, nil
}

// Handoffs lists handoffs in event order.
func (s *Store) Handoffs(ctx context.Context) ([]Handoff, error) {
	out := []Handoff{}
	rows, err := s.db.QueryContext(ctx, `SELECT id,seq,customer_id,reason FROM handoffs ORDER BY seq`)
	if err != nil {
		return nil, fmt.Errorf("list handoffs: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var v Handoff
		if err := rows.Scan(&v.ID, &v.Seq, &v.CustomerID, &v.Reason); err != nil {
			return nil, fmt.Errorf("list handoffs: %w", err)
		}
		out = append(out, v)
	}
	if err := rows.Err(); err != nil {
		return out, fmt.Errorf("list handoffs: %w", err)
	}
	return out, nil
}
