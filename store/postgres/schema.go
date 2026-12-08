package postgres

import (
	"context"
	"fmt"
	"hash/fnv"
	"regexp"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// DefaultSchema is the Postgres schema that holds every Postkeep object when
// Options.Schema is empty (ADR-0006 D3, ADR-0008 D4).
const DefaultSchema = "postkeep"

// MaxSchemaNameBytes is the longest schema name Postkeep accepts. It leaves
// room for suffixes such as "_jobs" on the notify channel inside Postgres's
// 63-byte identifier limit.
const MaxSchemaNameBytes = 48

// schemaNameRE is the ADR-0008 D4 name rule: lower-case, starting with a
// letter or underscore.
var schemaNameRE = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// normalizeSchema validates name and maps "" to DefaultSchema.
func normalizeSchema(name string) (string, error) {
	if name == "" {
		return DefaultSchema, nil
	}
	switch {
	case len(name) > MaxSchemaNameBytes:
		return "", fmt.Errorf("postgres: schema name %q is %d bytes, the limit is %d", name, len(name), MaxSchemaNameBytes)
	case !schemaNameRE.MatchString(name):
		return "", fmt.Errorf("postgres: schema name %q is invalid: use lower-case letters, digits and underscores, starting with a letter or underscore", name)
	case name == "public" || name == "information_schema" || strings.HasPrefix(name, "pg_"):
		return "", fmt.Errorf("postgres: schema name %q is reserved (public, information_schema and names starting with pg_ are not allowed)", name)
	}
	return name, nil
}

// quoteIdent returns name as a double-quoted Postgres identifier.
func quoteIdent(name string) string {
	return pgx.Identifier{name}.Sanitize()
}

// migrationLockKey is the advisory lock key held while migrating, so several
// processes starting at once apply each migration exactly once. The value is
// arbitrary but fixed; it spells "pkmigrat" in ASCII. It is the key for the
// default schema, shared with older binaries that take a session-level
// pg_advisory_lock, so rolling upgrades still exclude each other. Other
// schemas XOR it with the FNV-1a 64-bit hash of the schema name (ADR-0008 D6).
const migrationLockKey int64 = 0x706b6d6967726174

func lockKeyForSchema(schema string) int64 {
	if schema == DefaultSchema {
		return migrationLockKey
	}
	h := fnv.New64a()
	_, _ = h.Write([]byte(schema))
	return int64(uint64(migrationLockKey) ^ h.Sum64())
}

// notifyChannelForSchema is the LISTEN/NOTIFY channel for schema:
// "<schema>_jobs", "postkeep_jobs" by default. Channels are per database, so
// two Postkeep instances in different schemas of one database use different
// channels and do not wake each other.
func notifyChannelForSchema(schema string) string {
	return schema + "_jobs"
}

// schemaRewriter replaces the literal "postkeep." schema qualifier in SQL
// with the quoted, validated schema name. SQL stays written with "postkeep."
// (queries, generated sqlc code and migrations), so sqlc is untouched. For
// the default schema the rewriter is nil and nothing is rewritten.
//
// Only a "postkeep." that starts an identifier, outside string literals,
// quoted identifiers, dollar-quoted strings and comments, is replaced.
type schemaRewriter struct {
	replacement string // e.g. `"app_pk".`
	cache       sync.Map
}

func newSchemaRewriter(schema string) *schemaRewriter {
	if schema == DefaultSchema {
		return nil
	}
	return &schemaRewriter{replacement: quoteIdent(schema) + "."}
}

// rewrite returns sql with the schema qualifier replaced. A nil rewriter
// returns sql unchanged.
func (r *schemaRewriter) rewrite(sql string) string {
	if r == nil {
		return sql
	}
	if v, ok := r.cache.Load(sql); ok {
		return v.(string)
	}
	out, _ := rewriteSchema(sql, r.replacement)
	r.cache.Store(sql, out)
	return out
}

const defaultQualifier = DefaultSchema + "."

// sqlScan is the result of scanning SQL for the schema qualifier.
type sqlScan struct {
	out      string   // sql with code qualifiers replaced
	literals []string // string literals, in order
	code     int      // "postkeep." qualifiers in code (rewritten)
	inert    int      // "postkeep." occurrences in comments, literals and quoted identifiers
}

// scanSchema walks sql as the Postgres lexer does and replaces every
// "postkeep." that starts an identifier in code with replacement.
func scanSchema(sql, replacement string) sqlScan {
	var res sqlScan
	var b strings.Builder
	b.Grow(len(sql))
	count := func(seg string) int { return strings.Count(seg, defaultQualifier) }
	i := 0
	for i < len(sql) {
		c := sql[i]
		switch {
		case c == '-' && i+1 < len(sql) && sql[i+1] == '-':
			end := strings.IndexByte(sql[i:], '\n')
			if end < 0 {
				end = len(sql)
			} else {
				end += i + 1
			}
			res.inert += count(sql[i:end])
			b.WriteString(sql[i:end])
			i = end
		case c == '/' && i+1 < len(sql) && sql[i+1] == '*':
			end := blockCommentEnd(sql, i)
			res.inert += count(sql[i:end])
			b.WriteString(sql[i:end])
			i = end
		case c == '\'':
			end := quotedEnd(sql, i, '\'', isEscapeStringPrefix(sql, i))
			res.inert += count(sql[i:end])
			res.literals = append(res.literals, sql[i:end])
			b.WriteString(sql[i:end])
			i = end
		case c == '"':
			end := quotedEnd(sql, i, '"', false)
			res.inert += count(sql[i:end])
			b.WriteString(sql[i:end])
			i = end
		case c == '$':
			if tag, ok := dollarTag(sql, i); ok {
				closeTag := "$" + tag + "$"
				end := strings.Index(sql[i+len(closeTag):], closeTag)
				if end < 0 {
					end = len(sql)
				} else {
					end += i + 2*len(closeTag)
				}
				res.inert += count(sql[i:end])
				b.WriteString(sql[i:end])
				i = end
				continue
			}
			b.WriteByte(c)
			i++
		case !prevIsIdent(sql, i) && strings.HasPrefix(sql[i:], defaultQualifier):
			res.code++
			b.WriteString(replacement)
			i += len(defaultQualifier)
		default:
			b.WriteByte(c)
			i++
		}
	}
	res.out = b.String()
	return res
}

// rewriteSchema rewrites sql and also reports the string literals it saw, in
// order, so tests can check that no literal changed.
func rewriteSchema(sql, replacement string) (string, []string) {
	res := scanSchema(sql, replacement)
	return res.out, res.literals
}

// blockCommentEnd returns the index after the block comment starting at i.
// Postgres block comments nest.
func blockCommentEnd(sql string, i int) int {
	depth := 0
	for i < len(sql) {
		switch {
		case strings.HasPrefix(sql[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(sql[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return len(sql)
}

// quotedEnd returns the index after the quoted run starting at the quote at
// i. A doubled quote is an escaped quote. In escape strings (E'...') a
// backslash escapes the next byte.
func quotedEnd(sql string, i int, quote byte, escape bool) int {
	j := i + 1
	for j < len(sql) {
		switch {
		case escape && sql[j] == '\\':
			j += 2
		case sql[j] == quote:
			if j+1 < len(sql) && sql[j+1] == quote {
				j += 2
				continue
			}
			return j + 1
		default:
			j++
		}
	}
	return len(sql)
}

// isEscapeStringPrefix reports whether the quote at i opens an E'...' string.
func isEscapeStringPrefix(sql string, i int) bool {
	if i == 0 || (sql[i-1] != 'E' && sql[i-1] != 'e') {
		return false
	}
	return i < 2 || !isIdentByte(sql[i-2])
}

// dollarTag returns the tag of a dollar quote opening at i ($tag$ or $$).
// A tag follows the rules of an unquoted identifier without dollar signs, so
// a positional parameter such as $1 is not a dollar quote.
func dollarTag(sql string, i int) (string, bool) {
	j := i + 1
	if j < len(sql) && sql[j] == '$' {
		return "", true
	}
	if j >= len(sql) || !isTagStart(sql[j]) {
		return "", false
	}
	for j < len(sql) && (isTagStart(sql[j]) || isDigit(sql[j])) {
		j++
	}
	if j < len(sql) && sql[j] == '$' {
		return sql[i+1 : j], true
	}
	return "", false
}

func isTagStart(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || c >= utf8.RuneSelf
}

func isDigit(c byte) bool { return c >= '0' && c <= '9' }

// isIdentByte reports whether c can appear in an unquoted identifier.
func isIdentByte(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || isDigit(c) || c >= utf8.RuneSelf
}

// prevIsIdent reports whether the character before byte i continues an
// identifier, in which case "postkeep." at i does not start one.
func prevIsIdent(sql string, i int) bool {
	if i == 0 {
		return false
	}
	r, _ := utf8.DecodeLastRuneInString(sql[:i])
	if r < utf8.RuneSelf {
		return isIdentByte(byte(r))
	}
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// schemaDBTX wraps the sqlc DBTX seam and rewrites the schema qualifier in
// every statement.
//
// It implements only Exec, Query and QueryRow. If sqlc ever generates
// CopyFrom or batch queries, the build fails here, which is the safe
// direction: such statements would otherwise skip the rewrite.
type schemaDBTX struct {
	db DBTX
	rw *schemaRewriter
}

func (s schemaDBTX) Exec(ctx context.Context, sql string, args ...interface{}) (pgconn.CommandTag, error) {
	return s.db.Exec(ctx, s.rw.rewrite(sql), args...)
}

func (s schemaDBTX) Query(ctx context.Context, sql string, args ...interface{}) (pgx.Rows, error) {
	return s.db.Query(ctx, s.rw.rewrite(sql), args...)
}

func (s schemaDBTX) QueryRow(ctx context.Context, sql string, args ...interface{}) pgx.Row {
	return s.db.QueryRow(ctx, s.rw.rewrite(sql), args...)
}
