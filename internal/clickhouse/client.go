// Package clickhouse is a minimal ClickHouse HTTP client for the ELT load path.
// DDL and scalar queries go in the request body; bulk inserts stream an
// io.Reader as the body while the INSERT … FROM input(…) statement rides in the
// query parameter, so raw TSV is never buffered in memory.
package clickhouse

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/ClickHouse/clickhouse-go/v2/lib/driver"
)

type Client struct {
	baseURL  string
	database string
	http     *http.Client
	// aliases rewrites references to the default staging and reference
	// databases (cbioportal_raw., 'cbioportal_raw', ...) in SQL text.
	aliases *strings.Replacer
	// settings are ClickHouse settings every query of this client runs with
	// (WithSettings).
	settings map[string]string
	// drv is the clickhouse-go connection pool, shared by the clients
	// WithSettings derives.
	drv *driverPool
	// ctx, when set (WithContext), bounds every query of this client:
	// cancelling it stops the query on the server.
	ctx context.Context
	// tables caches the database's table names for EnsureTable, shared by
	// the clients derived from this one.
	tables *tableCache
	// wrap adds the authentication, log comment and observation to a
	// transport (New), for the transports of pinned clients (Pinned).
	wrap func(http.RoundTripper) http.RoundTripper
}

// tableCache is the set of a database's tables EnsureTable knows exist.
type tableCache struct {
	mu     sync.Mutex
	loaded bool
	names  map[string]bool
}

// driverPool is a clickhouse-go connection pool, opened on first use.
type driverPool struct {
	once sync.Once
	conn driver.Conn
	err  error
}

// WithSettings returns a client over the same connections whose queries
// also run with these ClickHouse settings (a query's own settings win).
func (c *Client) WithSettings(settings map[string]string) *Client {
	d := *c
	d.settings = maps.Clone(c.settings)
	if d.settings == nil {
		d.settings = map[string]string{}
	}
	maps.Copy(d.settings, settings)
	return &d
}

// WithDatabase returns a client over the same connections whose statements
// run in database db.
func (c *Client) WithDatabase(db string) *Client {
	d := *c
	d.database = db
	d.tables = &tableCache{}
	d.drv = &driverPool{}
	return &d
}

// WithContext returns a client over the same connections whose queries are
// bound to ctx, such as an API request's context: when the caller goes
// away, ClickHouse stops the query instead of running it to its time limit.
// A nil client (a server built without ClickHouse) stays nil.
func (c *Client) WithContext(ctx context.Context) *Client {
	if c == nil {
		return nil
	}
	d := *c
	d.ctx = ctx
	return &d
}

// context is the context the client's queries run under.
func (c *Client) context() context.Context {
	if c.ctx != nil {
		return c.ctx
	}
	return context.Background()
}

// Settings returns the settings WithSettings added to the client's queries.
func (c *Client) Settings() map[string]string { return maps.Clone(c.settings) }

// withClientSettings adds the client's settings that a request's URL
// settings do not set.
func (c *Client) withClientSettings(q url.Values) url.Values {
	if q == nil {
		q = url.Values{}
	}
	for k, v := range c.settings {
		if q.Get(k) == "" {
			q.Set(k, v)
		}
	}
	return q
}

// SetDatabaseAliases points SQL that names the default staging/reference
// databases at other ones (empty keeps the default).
func (c *Client) SetDatabaseAliases(rawDB, refDB string) {
	var pairs []string
	if rawDB != "" && rawDB != "cbioportal_raw" {
		pairs = append(pairs, "cbioportal_raw.", rawDB+".", "'cbioportal_raw'", "'"+rawDB+"'")
	}
	if refDB != "" && refDB != "cbioportal_ref" {
		pairs = append(pairs, "cbioportal_ref.", refDB+".", "'cbioportal_ref'", "'"+refDB+"'")
	}
	if len(pairs) > 0 {
		c.aliases = strings.NewReplacer(pairs...)
	}
}

func (c *Client) rewrite(sql string) string {
	if c.aliases == nil {
		return sql
	}
	return c.aliases.Replace(sql)
}

// New returns a client for the ClickHouse HTTP interface at baseURL (e.g.
// http://localhost:18123 or https://<host>:8443). Credentials come from
// CLICKHOUSE_USER / CLICKHOUSE_PASSWORD; without them requests are sent as
// ClickHouse's default user.
func New(baseURL, database string) *Client {
	user, password := os.Getenv("CLICKHOUSE_USER"), os.Getenv("CLICKHOUSE_PASSWORD")
	comment := logComment
	if comment == "" {
		comment = os.Getenv("CLICKHOUSE_LOG_COMMENT")
	}
	wrap := func(rt http.RoundTripper) http.RoundTripper {
		if user != "" {
			rt = authTransport{base: rt, user: user, password: password}
		}
		if comment != "" {
			rt = commentTransport{base: rt, comment: comment}
		}
		return observedTransport{base: rt}
	}
	return &Client{
		baseURL:  strings.TrimRight(baseURL, "/"),
		database: database,
		http:     &http.Client{Timeout: time.Hour, Transport: wrap(baseTransport)},
		drv:      &driverPool{},
		tables:   &tableCache{},
		wrap:     wrap,
	}
}

// Pinned returns a client like c that sends its requests over one
// connection of its own. A ClickHouse Cloud service sends every request of
// a connection to the same replica, so a pinned client's queries run on one
// replica while the connection stays open (see Replica). A client whose
// requests do not go over the network is returned as it is.
func (c *Client) Pinned() *Client {
	t, ok := baseTransport.(*http.Transport)
	if !ok || c.wrap == nil {
		return c
	}
	t = t.Clone()
	t.MaxConnsPerHost = 1
	t.MaxIdleConnsPerHost = 1
	d := *c
	d.http = &http.Client{Timeout: c.http.Timeout, Transport: c.wrap(t)}
	d.drv = &driverPool{}
	return &d
}

// Close closes the idle connections of a pinned client.
func (c *Client) Close() { c.http.CloseIdleConnections() }

// Replica is the name of the server that answers c's next query.
func (c *Client) Replica() (string, error) {
	out, err := c.post(nil, strings.NewReader("SELECT hostName()"))
	return strings.TrimSpace(out), err
}

// authTransport authenticates every request with ClickHouse's user headers.
type authTransport struct {
	base           http.RoundTripper
	user, password string
}

func (a authTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("X-ClickHouse-User", a.user)
	r.Header.Set("X-ClickHouse-Key", a.password)
	return a.base.RoundTrip(r)
}

// commentTransport sets ClickHouse's log_comment on every query, so the
// queries of one deployment (e.g. the API mirror) can be told apart in
// system.query_log even when deployments share a ClickHouse user.
type commentTransport struct {
	base    http.RoundTripper
	comment string
}

func (c commentTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	q := r.URL.Query()
	q.Set("log_comment", c.comment)
	r.URL.RawQuery = q.Encode()
	return c.base.RoundTrip(r)
}

// transport keeps enough idle connections for a page's burst of parallel API
// requests, each issuing several queries, to reuse them.
var transport = func() *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConns = 256
	t.MaxIdleConnsPerHost = 256
	return t
}()

// baseTransport carries the requests of the clients New creates.
var baseTransport http.RoundTripper = transport

// UseTransport makes the clients New creates from now on send their
// requests through rt instead of the network, e.g. to a ClickHouse engine
// in the process (internal/chdb). Their reads then decode JSON rows, as
// with CLICKHOUSE_DECODE=json, since clickhouse-go opens connections of
// its own.
func UseTransport(rt http.RoundTripper) {
	baseTransport = rt
	nativeReads = false
}

func (c *Client) Database() string { return c.database }

// Execute runs a statement/query against the client's database and returns the
// text response. Used for DDL and small scalar reads.
func (c *Client) Execute(sql string) (string, error) {
	c.noteDDL(sql)
	sql = c.rewrite(sql)
	for wait := alterRetryWait; ; wait *= 2 {
		out, err := c.post(url.Values{"database": {c.database}}, strings.NewReader(sql))
		if err == nil || !refusedAlter(err) || wait > alterRetryMax {
			return out, err
		}
		time.Sleep(wait)
	}
}

// ClickHouse refuses an ALTER or DELETE on a table while an earlier ALTER
// of it is still being applied (CANNOT_ASSIGN_ALTER), and an ALTER of a
// table another replica changed meanwhile (UNFINISHED), without running
// it, so Execute runs such a statement again, waiting alterRetryWait and
// then twice as long each time, up to about a minute in all.
const (
	alterRetryWait = 250 * time.Millisecond
	alterRetryMax  = 16 * time.Second
)

func refusedAlter(err error) bool {
	m := err.Error()
	return strings.Contains(m, "(CANNOT_ASSIGN_ALTER)") ||
		strings.Contains(m, "(UNFINISHED)") && strings.Contains(m, "has been changed by another replica")
}

// ExecuteServerwide runs a statement without selecting a database (for CREATE
// DATABASE, which must not assume the target exists).
func (c *Client) ExecuteServerwide(sql string) (string, error) {
	c.noteDDL(sql)
	return c.post(nil, strings.NewReader(sql))
}

// noteDDL forgets the cached table names (EnsureTable) before a statement
// that can remove or rename tables.
func (c *Client) noteDDL(sql string) {
	if c.tables == nil {
		return
	}
	head := strings.ToUpper(strings.TrimSpace(sql))
	for _, p := range []string{"DROP", "RENAME", "EXCHANGE"} {
		if strings.HasPrefix(head, p) {
			c.forgetTables()
			return
		}
	}
}

// InsertStream streams body as the payload of an INSERT. insertSQL must end with
// the input format, e.g. `… FROM input('a String') FORMAT TabSeparatedRaw`.
func (c *Client) InsertStream(insertSQL string, body io.Reader) error {
	q := url.Values{
		"database": {c.database},
		"query":    {insertSQL},
		"input_format_tsv_allow_variable_number_of_columns": {"1"},
	}
	_, err := c.post(q, body)
	return err
}

func (c *Client) post(query url.Values, body io.Reader) (string, error) {
	u := c.baseURL + "/?" + withSessionSettings(c.withClientSettings(query)).Encode()
	req, err := http.NewRequestWithContext(c.context(), http.MethodPost, u, body)
	if err != nil {
		return "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return "", fmt.Errorf("clickhouse transport: %w", err)
	}
	defer resp.Body.Close()
	out, readErr := io.ReadAll(resp.Body)
	if readErr != nil && resp.StatusCode/100 == 2 {
		return "", fmt.Errorf("clickhouse transport: reading response: %w", readErr)
	}
	if resp.StatusCode/100 != 2 && unfinishedOnInactiveReplicas(out) {
		return "", nil
	}
	if resp.StatusCode/100 != 2 {
		head := insertSQLHead(query.Get("query"))
		return "", fmt.Errorf("clickhouse HTTP %d %s: %s", resp.StatusCode, head, string(out))
	}
	return string(out), nil
}

// unfinishedOnInactiveReplicas reports ClickHouse's answer to an ALTER,
// mutation or lightweight delete run with alter_sync, mutations_sync or
// lightweight_deletes_sync 2 (ReplicaConsistentSettings) that every active
// replica applied, while some replicas are inactive: ClickHouse Cloud adds
// and removes replicas as it scales, and a removed one can stay listed as
// inactive for a while. The change is committed and the inactive replicas
// apply it when they come back, so it counts as done.
func unfinishedOnInactiveReplicas(body []byte) bool {
	return bytes.Contains(body, []byte("Code: 341.")) && bytes.Contains(body, []byte("some replicas are inactive"))
}

// Overloaded reports whether err is ClickHouse running out of memory or
// time, being too busy, or the connection to it breaking (a replica that
// restarts or is replaced): a failure of the moment, not of the statement
// or the data it reads.
func Overloaded(err error) bool {
	if err == nil {
		return false
	}
	m := err.Error()
	for _, s := range []string{"(MEMORY_LIMIT_EXCEEDED)", "(TIMEOUT_EXCEEDED)", "(SOCKET_TIMEOUT)", "(NETWORK_ERROR)",
		"(TOO_MANY_SIMULTANEOUS_QUERIES)", "(QUERY_WAS_CANCELLED)", "clickhouse transport:",
		"clickhouse HTTP 502", "clickhouse HTTP 503", "clickhouse HTTP 504"} {
		if strings.Contains(m, s) {
			return true
		}
	}
	return false
}

// processSettings are added to every request of this process (see
// SetProcessSettings).
var processSettings = map[string]string{}

// logComment tags every query of this process in system.query_log; when
// empty, $CLICKHOUSE_LOG_COMMENT does.
var logComment string

// SetLogComment tags every query of the clients New returns from now on with
// comment (ClickHouse's log_comment), e.g. the deployment's name.
func SetLogComment(comment string) { logComment = comment }

// SetProcessSettings makes every request of this process run with these
// settings, unless a request sets them itself. Call it before any request.
func SetProcessSettings(settings map[string]string) {
	for k, v := range settings {
		processSettings[k] = v
	}
}

// ReplicaConsistentSettings make a writer's requests see each other's effects
// on a replicated service such as ClickHouse Cloud, whose HTTP requests may
// reach different replicas: ALTERs, mutations and lightweight deletes return
// once every replica applied them, and reads see every insert acknowledged before them. Inserts
// are not deduplicated: a replicated table drops a block identical to one
// inserted before, so re-ingesting an unchanged file after deleting its rows
// would leave them deleted. Single-node servers ignore these settings.
var ReplicaConsistentSettings = map[string]string{
	"alter_sync": "2", "mutations_sync": "2", "lightweight_deletes_sync": "2", "select_sequential_consistency": "1", "insert_deduplicate": "0",
}

// withSessionSettings adds the settings every request runs with. Queries can
// embed id lists for a whole study (tens of thousands of samples), well past
// ClickHouse's default 256 KiB max_query_size.
func withSessionSettings(query url.Values) url.Values {
	if query == nil {
		query = url.Values{}
	}
	if query.Get("max_query_size") == "" {
		query.Set("max_query_size", "268435456")
	}
	for k, v := range processSettings {
		if query.Get(k) == "" {
			query.Set(k, v)
		}
	}
	return query
}

func insertSQLHead(q string) string {
	if len(q) > 120 {
		return q[:120] + "…"
	}
	return q
}

// DeleteWhere deletes rows with a lightweight DELETE, which marks them
// deleted instead of rewriting the table's data; background merges remove
// them later. It waits until every replica hides the rows
// (lightweight_deletes_sync = 2), so they are gone before any later count,
// making re-ingest idempotent. A DELETE waits for every replica even when
// it matches nothing (about a second on ClickHouse Cloud), so it is only
// sent when a row matches. A table that does not exist yet has nothing to
// delete; any other failure is returned, since the rows it leaves would be
// loaded a second time.
func (c *Client) DeleteWhere(table, where string) error {
	out, err := c.Execute(fmt.Sprintf("SELECT 1 FROM `%s`.`%s` WHERE %s LIMIT 1 FORMAT TSV", c.database, table, where))
	if err != nil {
		if strings.Contains(err.Error(), "UNKNOWN_TABLE") {
			return nil
		}
		return err
	}
	if strings.TrimSpace(out) == "" {
		return nil
	}
	_, err = c.Execute(fmt.Sprintf(
		"DELETE FROM `%s`.`%s` WHERE %s SETTINGS lightweight_deletes_sync = 2",
		c.database, table, where))
	return err
}

// CreateDatabase creates the client's database if it does not exist.
func (c *Client) CreateDatabase() error {
	return c.EnsureDatabase(c.database)
}

// EnsureDatabase creates database name unless it already exists. Existing
// databases are left alone without issuing CREATE DATABASE, so a user granted
// only table-level privileges on pre-provisioned databases can run imports.
func (c *Client) EnsureDatabase(name string) error {
	var out string
	var err error
	for try := 0; try < 3; try++ {
		if try > 0 {
			time.Sleep(time.Duration(try) * time.Second)
		}
		out, err = c.ExecuteServerwide(fmt.Sprintf(
			"SELECT count() FROM system.databases WHERE name = '%s' FORMAT TabSeparated",
			strings.ReplaceAll(name, "'", "\\'")))
		if t := strings.TrimSpace(out); err == nil && (t == "0" || t == "1") {
			break
		}
	}
	if err != nil {
		// A failed lookup is no sign that the database is missing: creating
		// it would need a privilege an import user may lack.
		return fmt.Errorf("looking up database %s: %w", name, err)
	}
	switch strings.TrimSpace(out) {
	case "1":
		return nil
	case "0":
	default:
		return fmt.Errorf("looking up database %s: unexpected answer %q", name, out)
	}
	_, err = c.ExecuteServerwide(fmt.Sprintf("CREATE DATABASE IF NOT EXISTS `%s`", name))
	return err
}

// TableColumns returns the set of column names on a table (empty if absent).
func (c *Client) TableColumns(table string) (map[string]bool, error) {
	sql := fmt.Sprintf(
		"SELECT name FROM system.columns WHERE database = '%s' AND table = '%s' FORMAT TabSeparated",
		c.database, table)
	text, err := c.Execute(sql)
	if err != nil {
		return nil, err
	}
	cols := map[string]bool{}
	for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		if line != "" {
			cols[line] = true
		}
	}
	return cols, nil
}

// EnsureTable runs ddl, a CREATE TABLE IF NOT EXISTS of table, unless the
// table is known to exist. Every DDL statement waits for all replicas on
// ClickHouse Cloud (up to a second), even one that changes nothing, so the
// database's tables are listed once and only missing ones are created.
func (c *Client) EnsureTable(table, ddl string) error {
	t := c.tables
	if t == nil {
		_, err := c.Execute(ddl)
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.loaded {
		text, err := c.Execute(fmt.Sprintf(
			"SELECT name FROM system.tables WHERE database = '%s' FORMAT TabSeparated", SQLLit(c.database)))
		if err != nil {
			return err
		}
		t.names = map[string]bool{}
		for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
			if line != "" {
				t.names[line] = true
			}
		}
		t.loaded = true
	}
	if t.names[table] {
		return nil
	}
	if _, err := c.Execute(ddl); err != nil {
		return err
	}
	t.names[table] = true
	return nil
}

// forgetTables drops the cached table names after DDL that removes tables.
func (c *Client) forgetTables() {
	c.tables.mu.Lock()
	c.tables.loaded = false
	c.tables.mu.Unlock()
}

// TableEngine returns a table's engine (e.g. "MergeTree", "View"), or ""
// when the client's database has no such table.
func (c *Client) TableEngine(table string) (string, error) {
	out, err := c.Execute(fmt.Sprintf(
		"SELECT engine FROM system.tables WHERE database = '%s' AND name = '%s' FORMAT TabSeparated",
		SQLLit(c.database), SQLLit(table)))
	return strings.TrimSpace(out), err
}

// TableExists reports whether a table exists in the client's database.
func (c *Client) TableExists(table string) (bool, error) {
	sql := fmt.Sprintf(
		"SELECT count() FROM system.tables WHERE database = '%s' AND name = '%s' FORMAT TabSeparated",
		c.database, table)
	text, err := c.Execute(sql)
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(text) != "0", nil
}

// CountForFile returns the rows loaded for a specific study + source file.
func (c *Client) CountForFile(table, studyID, sourceFile string) (uint64, error) {
	sql := fmt.Sprintf(
		"SELECT count() FROM `%s`.`%s` WHERE study_id = '%s' AND source_file = '%s' FORMAT TabSeparated",
		c.database, table, SQLLit(studyID), SQLLit(sourceFile))
	text, err := c.Execute(sql)
	if err != nil {
		return 0, err
	}
	var n uint64
	fmt.Sscan(strings.TrimSpace(text), &n)
	return n, nil
}

// SQLLit escapes a value for a single-quoted ClickHouse string literal.
func SQLLit(s string) string {
	s = strings.ReplaceAll(s, `\`, `\\`)
	return strings.ReplaceAll(s, `'`, `\'`)
}
