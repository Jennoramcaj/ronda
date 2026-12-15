package normalize

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSQL(t *testing.T) {
	tests := []struct{ name, in, want string }{
		// Real queries from the fixtures (sentry-laravel 4.31 with bindings off).
		{"mysql session", "select * from `sessions` where `id` = ? limit 1", "select * from `sessions` where `id` = ? limit ?"},
		{"mysql eager loading with an inlined key", "select * from `posts` where `posts`.`author_id` in (1)", "select * from `posts` where `posts`.`author_id` in (?)"},
		{"mysql n+1", "select * from `posts` where `posts`.`author_id` = ? and `posts`.`author_id` is not null", "select * from `posts` where `posts`.`author_id` = ? and `posts`.`author_id` is not null"},
		{"mysql upsert", "insert into `cache` (`expiration`, `key`, `value`) values (?, ?, ?) on duplicate key update `expiration` = values(`expiration`), `key` = values(`key`), `value` = values(`value`)",
			"insert into `cache` (`expiration`, `key`, `value`) values (?, ?, ?) on duplicate key update `expiration` = values(`expiration`), `key` = values(`key`), `value` = values(`value`)"},
		{"mysql delete in", "delete from `cache` where `key` in (?, ?)", "delete from `cache` where `key` in (?)"},
		{"mysql count", "select count(*) as `aggregate` from `authors`", "select count(*) as `aggregate` from `authors`"},
		{"mysql for update", "select * from `jobs` where `id` = ? limit 1 for update", "select * from `jobs` where `id` = ? limit ? for update"},
		{"mysql sleep", "select sleep(0.3) as slept, count(*) as posts from posts where title like ?", "select sleep(?) as slept, count(*) as posts from posts where title like ?"},
		{"pgsql order and limit", `select "title" from "posts" order by "created_at" desc limit 5`, `select "title" from "posts" order by "created_at" desc limit ?`},
		{"pgsql ilike", "select id from posts where title ilike ? and id > ? order by id limit 3", "select id from posts where title ilike ? and id > ? order by id limit ?"},
		{"sqlite upsert", `insert into "cache" ("expiration", "key", "value") values (?, ?, ?) on conflict ("key") do update set "expiration" = "excluded"."expiration", "key" = "excluded"."key", "value" = "excluded"."value"`,
			`insert into "cache" ("expiration", "key", "value") values (?, ?, ?) on conflict ("key") do update set "expiration" = "excluded"."expiration", "key" = "excluded"."key", "value" = "excluded"."value"`},
		{"sqlite in", `select * from "posts" where "posts"."author_id" in (1)`, `select * from "posts" where "posts"."author_id" in (?)`},

		// Built cases.
		{"escaped quotes", `select * from t where a = 'it''s' and b = 'a\'b' and c = "col"`, `select * from t where a = ? and b = ? and c = "col"`},
		{"json in a string", `insert into t (doc) values ('{"a": [1, 2], "b": "x, y"}')`, `insert into t (doc) values (?)`},
		{"line comment", "select 1 -- why\nfrom t", "select ? from t"},
		{"block comment", "/* controller:posts */ select /*+ index(t) */ a from t", "select a from t"},
		{"numbered placeholders and a cast", "select * from t where id = $1 and created_at > $2::timestamptz", "select * from t where id = ? and created_at > ?::timestamptz"},
		{"named placeholders", "update t set a = :a where id = :id", "update t set a = ? where id = ?"},
		{"dollar-quoted string", "select $$it's$$, $tag$x$tag$", "select ?, ?"},
		{"numbers", "select 1, -2, 3.5, .5, 1e10, 0xFF from t where a > -1 and b - 1 = c", "select ?, ?, ?, ?, ?, ? from t where a > ? and b - ? = c"},
		{"prefixed strings", "select N'x', E'y\\n', X'0A'", "select ?, ?, ?"},
		{"whitespace", "select\n\t a ,b\nfrom   t  where a=1", "select a, b from t where a = ?"},
		{"operators", "select a from t where a>=1 and b<>2 and c != 3 and d->>'k' = 'v' and e || 'x' = f", "select a from t where a >= ? and b <> ? and c != ? and d ->> ? = ? and e || ? = f"},
		{"bracket identifiers", "select [name] from [dbo].[users] where [id] = 5", "select [name] from [dbo].[users] where [id] = ?"},
		{"offset", "select * from t limit 10 offset 20", "select * from t limit ? offset ?"},
		{"trailing semicolon", "select 1;", "select ?"},
		{"multi-row values", "insert into t (a, b) values (1, 'x'), (2, 'y'), (3, 'z')", "insert into t (a, b) values (?, ?)"},
		{"in with subquery is kept", "select * from t where id in (select id from u where x = 1)", "select * from t where id in (select id from u where x = ?)"},
		{"in without space", "select * from t where id in(1,2,3)", "select * from t where id in(?)"},
		{"identifiers with digits", "select t1.col_2 from t1", "select t1.col_2 from t1"},
		{"unterminated string", "select 'oops", "select ?"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SQL(tt.in); got != tt.want {
				t.Errorf("SQL(%q)\n got %q\nwant %q", tt.in, got, tt.want)
			}
		})
	}
}

func TestSQLInListsAndRows(t *testing.T) {
	one := SQL("select * from t where id in (7)")
	many := SQL("select * from t where id in (" + strings.TrimSuffix(strings.Repeat("123, ", 500), ", ") + ")")
	placeholders := SQL("select * from t where id in (" + strings.TrimSuffix(strings.Repeat("?, ", 500), ", ") + ")")
	if one != "select * from t where id in (?)" || many != one || placeholders != one {
		t.Errorf("IN lists:\n%q\n%q\n%q", one, many, placeholders)
	}

	rows := make([]string, 300)
	for i := range rows {
		rows[i] = "(" + strings.Repeat("?, ", 5) + "'row')"
	}
	if got := SQL("insert into t (a, b, c, d, e, f) values " + strings.Join(rows, ", ")); got != "insert into t (a, b, c, d, e, f) values (?, ?, ?, ?, ?, ?)" {
		t.Errorf("many rows: %q", got)
	}
}

func TestQueriesThatDifferOnlyInValuesShareAHash(t *testing.T) {
	same := [][2]string{
		{"select * from users where id = 1", "select * from users where id = 42"},
		{"select * from users where email = 'a@example.com'", "select * from users where email='b@example.com'"},
		{"select * from t where id in (1, 2)", "select * from t where id in (3, 4, 5, 6)"},
		{"insert into t (a) values (1)", "insert into t (a) values (1), (2)"},
		{"select * from t where a = -1", "select * from t where a = 2"},
		{"select * from t limit 10", "select * from t  limit 20"},
		{"select * from t where x = $1", "select * from t where x = :x"},
	}
	for _, p := range same {
		if a, b := GroupHash("db.sql.query", SQL(p[0]), ""), GroupHash("db.sql.query", SQL(p[1]), ""); a != b {
			t.Errorf("%q and %q have different hashes (%q, %q)", p[0], p[1], SQL(p[0]), SQL(p[1]))
		}
	}
	different := [][2]string{
		{"select * from users where id = 1", "select * from posts where id = 1"},
		{"select a from t", "select b from t"},
		{"select * from t where a = 1", "select * from t where a > 1"},
		{"select * from `t`", `select * from "t"`},
	}
	for _, p := range different {
		if GroupHash("db.sql.query", SQL(p[0]), "") == GroupHash("db.sql.query", SQL(p[1]), "") {
			t.Errorf("%q and %q share a hash", p[0], p[1])
		}
	}
	if GroupHash("db.sql.query", "select ?", "app") == GroupHash("db.sql.query", "select ?", "logs") {
		t.Error("the same query on two connections is two groups")
	}
	if GroupHash("db.sql.query", "select ?", "") == GroupHash("db.sql.query", "select ?", "app") {
		t.Error("a query with and without a connection is two groups")
	}
	if GroupHash("db.sql.query", "select ?", "") == GroupHash("cache.get", "select ?", "") {
		t.Error("the op is not part of the hash")
	}
}

func TestURL(t *testing.T) {
	tests := map[string]string{
		"GET http://127.0.0.1:8001/scenarios/http-target/12345":                                "GET http://127.0.0.1:8001/scenarios/http-target/{id}",
		"GET http://127.0.0.1:8001/scenarios/http-target/9f1c2e8a-4b5d-4e6f-8a7b-0c1d2e3f4a5b": "GET http://127.0.0.1:8001/scenarios/http-target/{id}",
		"GET http://127.0.0.1:8001/scenarios/http-target/a3f9b2c4d5e6f708":                     "GET http://127.0.0.1:8001/scenarios/http-target/{id}",
		"https://api.example.com/v2/orders/42/items?page=2&token=x#frag":                       "https://api.example.com/v2/orders/{id}/items",
		"/api/items/42.json?expand=author":                                                     "/api/items/{id}.json",
		"/reports/2026-12-09/summary":                                                          "/reports/{date}/summary",
		"POST https://example.com":                                                             "POST https://example.com",
		"/users/me/settings":                                                                   "/users/me/settings",
		"/assets/deadbeefcafe/app.js":                                                          "/assets/deadbeefcafe/app.js",
		"GET https://api.example.com/users/jane.doe@example.com/orders":                        "GET https://api.example.com/users/{email}/orders",
		"GET https://api.example.com/users/jane%40example.com":                                 "GET https://api.example.com/users/{email}",
		"GET https://user:secret@api.example.com/v1/me":                                        "GET https://api.example.com/v1/me",
		"/reset/eyJhbGciOiJIUzI1NiJ9xQ3vZ8kLmN2pR7tY":                                          "/reset/{token}",
		"/files/aGVsbG8gd29ybGQgMTIzNDU2Nzg5MA==.pdf":                                          "/files/{token}.pdf",
		"/docs/getting-started-with-laravel":                                                   "/docs/getting-started-with-laravel",
		"/oauth/callback":                                                                      "/oauth/callback",
		"POST https://user:secret@example.com":                                                 "POST https://example.com",
	}
	for in, want := range tests {
		if got := URL(in); got != want {
			t.Errorf("URL(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCacheKey(t *testing.T) {
	tests := map[string]string{
		"user:42:profile": "user:{id}:profile",
		"post:9f1c2e8a-4b5d-4e6f-8a7b-0c1d2e3f4a5b:views": "post:{id}:views",
		"report:2026-12-09:totals":                        "report:{date}:totals",
		"sandbox:authors":                                 "sandbox:authors",
		"laravel_cache/users/7|v2":                        "laravel_cache/users/{id}|v2",
		"user:1:a, user:2:a":                              "user:{id}:a, user:{id}:a",
		"session:jane.doe@example.com:cart":               "session:{email}:cart",
		"token|Zm9vYmFyYmF6cXV4MTIzNDU2Nzg5":              "token|{token}",
	}
	for in, want := range tests {
		if got := CacheKey(in); got != want {
			t.Errorf("CacheKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDescriptionByOp(t *testing.T) {
	if got := Description("db.sql.query", "select 1"); got != "select ?" {
		t.Errorf("db: %q", got)
	}
	if got := Description("http.client", "GET https://x.test/a/1?b=2"); got != "GET https://x.test/a/{id}" {
		t.Errorf("http.client: %q", got)
	}
	if got := Description("cache.get", "user:1"); got != "user:{id}" {
		t.Errorf("cache: %q", got)
	}
	if got := Description("view.render", "posts.show"); got != "posts.show" {
		t.Errorf("other: %q", got)
	}
	if got := Description("db.sql.query", strings.Repeat("select a from t; ", 1000)); len(got) > MaxLength {
		t.Errorf("not cut: %d bytes", len(got))
	}
}

// FuzzNormalizeURL checks that URLs and cache keys of any shape normalize
// to a bounded, stable form: normalizing again changes nothing.
func FuzzNormalizeURL(f *testing.F) {
	for _, s := range []string{
		"GET https://user:pw@api.example.com/users/jane@example.com/42?x=1#y",
		"/files/aGVsbG8gd29ybGQgMTIzNDU2Nzg5MA==.pdf",
		"user:9f1c2e8a-4b5d-4e6f-8a7b-0c1d2e3f4a5b:2026-12-09|v2, a/b",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for name, fn := range map[string]func(string) string{"URL": URL, "CacheKey": CacheKey} {
			got := fn(s)
			if len(got) > MaxLength {
				t.Fatalf("%s(%q) is %d bytes", name, s, len(got))
			}
			if again := fn(got); again != got && len(got) < MaxLength {
				t.Fatalf("%s not idempotent:\n in  %q\n out %q\n out %q", name, s, got, again)
			}
		}
	})
}

func FuzzNormalizeSQL(f *testing.F) {
	for _, s := range []string{
		"select * from `posts` where `posts`.`author_id` in (1, 2)",
		`insert into "cache" ("k") values (?) on conflict ("k") do update set "k" = "excluded"."k"`,
		"select $1::int, :name, 'it''s', $$x$$, /* c */ 0x1f -- end",
		"select [a] from t where b->>'c' = -1",
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, q string) {
		got := SQL(q)
		if len(got) > MaxLength || !utf8.ValidString(got) && utf8.ValidString(q) {
			t.Fatalf("SQL(%q) = %q", q, got)
		}
		if again := SQL(got); again != got && utf8.ValidString(q) && len(got) < MaxLength {
			t.Fatalf("not idempotent:\n in  %q\n out %q\n out %q", q, got, again)
		}
	})
}
