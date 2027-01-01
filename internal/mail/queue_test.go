// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package mail

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/holzcloud/holzcloud-cms/internal/db"
	"github.com/holzcloud/holzcloud-cms/internal/db/dbtest"
)

func newTestDB(t *testing.T) *db.DB {
	t.Helper()
	database := dbtest.Open(t)
	return database
}

// Queueing must never connect anywhere: a request that waits for a mail server
// is a request that fails when it does not answer.
func TestEinreihenVerbindetNicht(t *testing.T) {
	database := newTestDB(t)
	// A host that is guaranteed not to exist. If Enqueue connected, this test
	// would hang instead of running through.
	q := NewQueue(database, NewSender(Config{
		Host: "gibt.es.nicht.invalid", From: "cms@example.test", Timeout: time.Second,
	}), slog.New(slog.DiscardHandler))

	if err := q.Enqueue(context.Background(), 0, Message{
		To: "eva@example.test", Subject: "Test", Body: "Text",
	}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}

	st, err := q.Status(context.Background())
	if err != nil {
		t.Fatalf("Status: %v", err)
	}
	if st.Pending != 1 {
		t.Errorf("Pending = %d, want 1", st.Pending)
	}
}

// A message that gets through is delivered and noted as delivered.
func TestFlushStelltZuUndVermerktEs(t *testing.T) {
	database := newTestDB(t)
	server := neuerTestserver(t)
	q := NewQueue(database, NewSender(Config{
		Host: server.host, Port: server.port, From: "cms@example.test", TLS: "none",
	}), slog.New(slog.DiscardHandler))

	ctx := context.Background()
	if err := q.Enqueue(ctx, 0, Message{
		To: "eva@example.test", Subject: "Einladung", Body: "Hallo",
	}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	zugestellt := server.messages()
	if len(zugestellt) != 1 {
		t.Fatalf("%d Nachrichten kamen an, want 1", len(zugestellt))
	}
	if !strings.Contains(zugestellt[0], "Subject: Einladung") {
		t.Errorf("die Nachricht sieht falsch aus:\n%s", zugestellt[0])
	}

	st, _ := q.Status(ctx)
	if st.Pending != 0 || st.LastSent == nil {
		t.Errorf("after sending: Pending=%d, LastSent=%v", st.Pending, st.LastSent)
	}

	// And a second pass does not send it once more.
	if err := q.Flush(ctx); err != nil {
		t.Fatalf("zweites Flush: %v", err)
	}
	if n := len(server.messages()); n != 1 {
		t.Errorf("die Nachricht ging %d mal raus", n)
	}
}

// A single dot on a line of its own is doubled on the wire exactly once — not
// zero times, or the message breaks off, and not twice, or it arrives with two
// dots.
//
// That can only be checked here, where a real SMTP session runs: compose alone
// never sees the escaping, because textproto.DotWriter does it.
func TestPunktAufDerLeitungGenauEinmalVerdoppelt(t *testing.T) {
	database := newTestDB(t)
	server := neuerTestserver(t)
	q := NewQueue(database, NewSender(Config{
		Host: server.host, Port: server.port, From: "cms@example.test", TLS: "none",
	}), slog.New(slog.DiscardHandler))

	ctx := context.Background()
	if err := q.Enqueue(ctx, 0, Message{
		To: "eva@example.test", Subject: "Anfrage",
		Body: "Erste Zeile\n.\nZweite Zeile",
	}); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	zugestellt := server.messages()
	if len(zugestellt) != 1 {
		t.Fatalf("%d Nachrichten kamen an", len(zugestellt))
	}
	if !strings.Contains(zugestellt[0], "\r\n..\r\n") {
		t.Errorf("the dot was not doubled:\n%q", zugestellt[0])
	}
	if strings.Contains(zugestellt[0], "\r\n...\r\n") {
		t.Errorf("the dot was doubled twice:\n%q", zugestellt[0])
	}
}

// A mail server that does not answer must not lose the message — and it must
// not be asked again straight away either.
func TestFehlschlagWirdSpaeterErneutVersucht(t *testing.T) {
	database := newTestDB(t)
	q := NewQueue(database, NewSender(Config{
		Host: "127.0.0.1", Port: 1, From: "cms@example.test", TLS: "none",
		Timeout: 500 * time.Millisecond,
	}), slog.New(slog.DiscardHandler))

	ctx := context.Background()
	if err := q.Enqueue(ctx, 0, Message{To: "eva@example.test", Subject: "A", Body: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Fatalf("Flush: %v", err)
	}

	var attempts int
	var nextTry string
	if err := database.Read.QueryRow(
		`SELECT attempts, next_try FROM mail_outbox WHERE sent_at IS NULL`).
		Scan(&attempts, &nextTry); err != nil {
		t.Fatalf("die Nachricht ist verschwunden: %v", err)
	}
	if attempts != 1 {
		t.Errorf("attempts = %d, want 1", attempts)
	}
	// The next attempt lies in the future, or the job would run into the same
	// wall every thirty seconds.
	next, err := time.Parse(timeLayout, nextTry)
	if err != nil {
		t.Fatalf("next_try ist unlesbar: %v", err)
	}
	if !next.After(time.Now().UTC()) {
		t.Errorf("next_try is not in the future: %s", nextTry)
	}

	st, _ := q.Status(ctx)
	if st.LastError == "" {
		t.Error("the reason was not recorded")
	}

	// And Retry brings it back into the present, for the operator who has just
	// corrected the password.
	if n, err := q.Retry(ctx); err != nil || n != 1 {
		t.Errorf("Retry: %d, %v", n, err)
	}
}

// Ohne eingerichteten Mailserver bleibt alles liegen, statt zu scheitern.
func TestOhneMailserverBleibtLiegen(t *testing.T) {
	database := newTestDB(t)
	q := NewQueue(database, NewSender(Config{}), slog.New(slog.DiscardHandler))

	ctx := context.Background()
	if err := q.Enqueue(ctx, 0, Message{To: "eva@example.test", Subject: "A", Body: "x"}); err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if err := q.Flush(ctx); err != nil {
		t.Errorf("Flush without a mail server is an error: %v", err)
	}
	st, _ := q.Status(ctx)
	if st.Configured {
		t.Error("meldet sich als eingerichtet")
	}
	if st.Pending != 1 {
		t.Errorf("Pending = %d, want 1", st.Pending)
	}
}

// --- ein sehr kleiner SMTP-Server -------------------------------------------

// testserver speaks just enough SMTP to satisfy net/smtp.
//
// A real server in the test and not a mocked sender: what can go wrong here is
// precisely the order of the commands and the format of the data, and only
// something that really listens checks either.
type testserver struct {
	host string
	port int

	mu   sync.Mutex
	msgs []string
}

func (s *testserver) messages() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, len(s.msgs))
	copy(out, s.msgs)
	return out
}

func neuerTestserver(t *testing.T) *testserver {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	t.Cleanup(func() { ln.Close() })

	addr := ln.Addr().(*net.TCPAddr)
	s := &testserver{host: "127.0.0.1", port: addr.Port}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go s.handle(conn)
		}
	}()
	return s
}

func (s *testserver) handle(conn net.Conn) {
	defer conn.Close()
	r := bufio.NewReader(conn)
	w := func(format string, args ...any) {
		fmt.Fprintf(conn, format+"\r\n", args...)
	}

	w("220 test ESMTP")
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return
		}
		cmd := strings.ToUpper(strings.TrimSpace(line))
		switch {
		case strings.HasPrefix(cmd, "EHLO"), strings.HasPrefix(cmd, "HELO"):
			w("250-test")
			w("250 SIZE 10240000")
		case strings.HasPrefix(cmd, "MAIL FROM"), strings.HasPrefix(cmd, "RCPT TO"):
			w("250 OK")
		case cmd == "DATA":
			w("354 los")
			var body strings.Builder
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				if l == ".\r\n" {
					break
				}
				body.WriteString(l)
			}
			s.mu.Lock()
			s.msgs = append(s.msgs, body.String())
			s.mu.Unlock()
			w("250 angenommen")
		case cmd == "QUIT":
			w("221 tschüss")
			return
		default:
			w("250 OK")
		}
	}
}

// Counting and inserting are one step: requests that arrive together can not
// all see the same count.
func TestEnqueueCappedHoldsTheLimitInParallel(t *testing.T) {
	database := newTestDB(t)
	ctx := context.Background()
	q := NewQueue(database, NewSender(Config{}), slog.New(slog.DiscardHandler))
	accounts := NewAccounts(database, testSecret, NewSender(Config{}))
	site := newWebsite(t, accounts, "Hofladen")
	other := newWebsite(t, accounts, "Velowerkstatt")

	spellings := []string{"eva@example.test", "EVA@example.test", "eva+a@example.test", "eva@example.test."}
	var wg sync.WaitGroup
	errs := make([]error, 20)
	for i := range errs {
		wg.Go(func() {
			errs[i] = q.EnqueueCapped(ctx, site, Message{
				To: spellings[i%len(spellings)], Subject: "s", Body: "b",
			}, 3, time.Hour)
		})
	}
	wg.Wait()

	refused := 0
	for _, err := range errs {
		switch {
		case errors.Is(err, ErrRecipientLimit):
			refused++
		case err != nil:
			t.Errorf("EnqueueCapped: %v", err)
		}
	}
	var stored int
	if err := database.Read.QueryRow(`SELECT COUNT(*) FROM mail_outbox`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored != 3 || refused != 17 {
		t.Errorf("%d stored and %d refused, want 3 and 17", stored, refused)
	}

	// The limit is one website's and one mailbox's.
	for _, c := range []struct {
		site int64
		to   string
	}{{other, "eva@example.test"}, {site, "adam@example.test"}, {0, "eva@example.test"}} {
		if err := q.EnqueueCapped(ctx, c.site, Message{To: c.to, Subject: "s", Body: "b"}, 3, time.Hour); err != nil {
			t.Errorf("website %d, %s: %v", c.site, c.to, err)
		}
	}
	if err := q.EnqueueCapped(ctx, site, Message{To: "nobody", Subject: "s"}, 3, time.Hour); err == nil {
		t.Error("an address that is none was queued")
	}
}

func TestSameMailbox(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"eva@example.test", "EVA@Example.TEST", true},
		{"eva@example.test", "eva+news@example.test", true},
		{"eva@example.test", "eva@example.test.", true},
		{"eva@example.test", "ev\u200ba@example.test", true},
		{"eva@example.test", "adam@example.test", false},
		{"eva@example.test", "eva@example.com", false},
		{"+eva@example.test", "+adam@example.test", false},
	} {
		if got := SameMailbox(c.a, c.b); got != c.want {
			t.Errorf("SameMailbox(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}
