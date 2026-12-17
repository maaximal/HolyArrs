package accounts

import (
	"context"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/webserver"
)

// CallerDisplayName resolves only the caller's own profile for external clients.
func CallerDisplayName(ctx context.Context, q conn) string {
	c, ok := webserver.From(ctx)
	if !ok {
		return ""
	}
	name, _ := displayName(ctx, q, c.UserID)
	if name == "" {
		return c.Name
	}
	return name
}

// displayName is the display name a person set, "" when none.
func displayName(ctx context.Context, q conn, userID int64) (string, error) {
	var name string
	err := q.QueryRowContext(ctx, "SELECT display_name FROM user_profiles WHERE user_id = ?", userID).Scan(&name)
	return name, err
}

// putDisplayName sets a person's display name, or replaces it.
func putDisplayName(ctx context.Context, q conn, userID int64, name string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO user_profiles (user_id, display_name) VALUES (?, ?)
			ON CONFLICT (user_id) DO UPDATE SET display_name = excluded.display_name`, userID, name)
	return err
}

// language is the language a person picked, "" when they follow the browser.
func language(ctx context.Context, q conn, userID int64) (string, error) {
	var l string
	err := q.QueryRowContext(ctx, "SELECT language FROM user_profiles WHERE user_id = ?", userID).Scan(&l)
	return l, err
}

// putLanguage sets a person's language and keeps their display name.
func putLanguage(ctx context.Context, q conn, userID int64, l string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO user_profiles (user_id, display_name, language) VALUES (?, '', ?)
			ON CONFLICT (user_id) DO UPDATE SET language = excluded.language`, userID, l)
	return err
}

// AccountLanguages are the languages people picked for their accounts,
// besides English, each once.
func AccountLanguages(ctx context.Context, q conn) []string {
	rows, err := q.QueryContext(ctx, "SELECT DISTINCT language FROM user_profiles WHERE language NOT IN ('', 'en') ORDER BY language")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var l string
		if rows.Scan(&l) == nil {
			out = append(out, l)
		}
	}
	return out
}

// HasOwner reports whether an owner account exists.
func HasOwner(ctx context.Context, q conn) bool {
	_, _, err := ownerIdentity(ctx, q)
	return err == nil
}

// OwnerLanguage is the language the active owner picked, "" when none (or no
// owner yet). Alerts use it for the words they send out.
func OwnerLanguage(ctx context.Context, q conn) string {
	id, _, err := ownerIdentity(ctx, q)
	if err != nil {
		return ""
	}
	l, _ := language(ctx, q, id)
	return l
}

// opensOn is the page a person's app opens on: "home" (the default, also
// when they have no profile row yet), "explore", "popular" or "library".
func opensOn(ctx context.Context, q conn, userID int64) (string, error) {
	var p string
	err := q.QueryRowContext(ctx, "SELECT opens_on FROM user_profiles WHERE user_id = ?", userID).Scan(&p)
	if err != nil {
		return "home", err
	}
	return p, nil
}

// putOpensOn sets the page a person's app opens on and keeps the rest of
// their profile.
func putOpensOn(ctx context.Context, q conn, userID int64, p string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO user_profiles (user_id, display_name, opens_on) VALUES (?, '', ?)
			ON CONFLICT (user_id) DO UPDATE SET opens_on = excluded.opens_on`, userID, p)
	return err
}
