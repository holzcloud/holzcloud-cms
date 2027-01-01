// SPDX-FileCopyrightText: 2026 holzcloud.ch
// SPDX-License-Identifier: AGPL-3.0-only

package auth

import (
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fixedClock lets the tests advance time without sleeping.
type fixedClock struct{ t time.Time }

func (c *fixedClock) now() time.Time          { return c.t }
func (c *fixedClock) advance(d time.Duration) { c.t = c.t.Add(d) }

func newTestLimiter(max int, window time.Duration) (*LoginLimiter, *fixedClock) {
	clock := &fixedClock{t: time.Unix(1_700_000_000, 0)}
	l := NewLoginLimiter(max, window)
	l.now = clock.now
	return l, clock
}

// A wrong guess keeps its reservation, so a client is blocked after its limit
// and nobody else is.
func TestThrottleBlocksAClientAfterMaxFailures(t *testing.T) {
	th, _ := newTestThrottle(3, 100, time.Minute)

	for i := 0; i < 3; i++ {
		a, _ := th.Reserve("ip:1.2.3.4", "")
		if a == nil {
			t.Fatalf("attempt %d was blocked before the limit", i+1)
		}
		a.Fail()
	}

	if a, _ := th.Reserve("ip:1.2.3.4", ""); a != nil {
		t.Error("expected the key to be blocked after reaching the limit")
	}
	// A different client must be unaffected.
	if a, _ := th.Reserve("ip:5.6.7.8", ""); a == nil {
		t.Error("an unrelated key was blocked")
	}
}

func TestThrottleWindowExpires(t *testing.T) {
	th, clock := newTestThrottle(2, 100, time.Minute)

	for i := 0; i < 2; i++ {
		a, _ := th.Reserve("ip:1.2.3.4", "")
		a.Fail()
	}
	if a, _ := th.Reserve("ip:1.2.3.4", ""); a != nil {
		t.Fatal("expected the key to be blocked")
	}

	clock.advance(61 * time.Second)

	if a, _ := th.Reserve("ip:1.2.3.4", ""); a == nil {
		t.Error("expected the block to lift once the window passed")
	}
}

// Any one axis over its limit blocks: an account hammered from rotating
// addresses stays blocked for a fresh address.
func TestThrottleBlocksWhenTheAccountIsOverTheLimit(t *testing.T) {
	th, _ := newTestThrottle(10, 2, time.Minute)

	for _, client := range []string{"ip:1.1.1.1", "ip:2.2.2.2"} {
		a, _ := th.Reserve(client, "victim@example.com")
		a.Fail()
	}

	if a, _ := th.Reserve("ip:9.9.9.9", "victim@example.com"); a != nil {
		t.Error("expected a fresh IP to still be blocked by the account counter")
	}
}

// The refusal says how long until there is room: the oldest failure is 20s old,
// so 40s of the 60s window remain.
func TestThrottleRetryAfter(t *testing.T) {
	th, clock := newTestThrottle(2, 100, time.Minute)

	if got := th.RetryAfter("ip:1.2.3.4", ""); got != 0 {
		t.Errorf("RetryAfter on an unused key = %v; want 0", got)
	}

	a, _ := th.Reserve("ip:1.2.3.4", "")
	a.Fail()
	clock.advance(20 * time.Second)
	a, _ = th.Reserve("ip:1.2.3.4", "")
	a.Fail()

	if got := th.RetryAfter("ip:1.2.3.4", ""); got != 40*time.Second {
		t.Errorf("RetryAfter = %v; want 40s", got)
	}
	a, wait := th.Reserve("ip:1.2.3.4", "")
	if a != nil || wait != 40*time.Second {
		t.Errorf("a refused Reserve answered %v after %v; want nil after 40s", a, wait)
	}
}

// The per-account limit must be loose enough that a single attacker cannot lock
// a known admin address out just by failing the client limit.
func TestLoginThrottleClientLockoutDoesNotLockTheAccount(t *testing.T) {
	throttle := NewLoginThrottle(3, 100, time.Minute).login

	for i := 0; i < 3; i++ {
		a, _ := throttle.Reserve("1.2.3.4", "admin@example.com")
		a.Fail()
	}

	if a, _ := throttle.Reserve("1.2.3.4", "admin@example.com"); a != nil {
		t.Error("expected the attacking client to be blocked")
	}
	// The legitimate admin, coming from a different address, must still get in.
	if a, _ := throttle.Reserve("5.6.7.8", "admin@example.com"); a == nil {
		t.Error("a single attacker locked the account for everyone else")
	}
}

// A distributed attack against one account is still caught by the account limit.
func TestLoginThrottleBlocksAccountAfterManyFailures(t *testing.T) {
	throttle := NewLoginThrottle(3, 10, time.Minute).login

	for i := 0; i < 10; i++ {
		// Every attempt from a different address, so the client limit never trips.
		a, _ := throttle.Reserve(string(rune('a'+i)), "admin@example.com")
		if a == nil {
			t.Fatalf("attempt %d was blocked before the account limit", i+1)
		}
		a.Fail()
	}

	if a, _ := throttle.Reserve("fresh-address", "admin@example.com"); a != nil {
		t.Error("expected the account limit to catch a distributed attack")
	}
	if a, _ := throttle.Reserve("fresh-address", "other@example.com"); a == nil {
		t.Error("an unrelated account was blocked")
	}
}

// A successful login clears the account's key, so the next typo does not lock
// out somebody who just proved they know the password.
func TestLoginThrottleSuccessClearsTheAccount(t *testing.T) {
	throttle := NewLoginThrottle(10, 2, time.Minute).login

	a, _ := throttle.Reserve("1.2.3.4", "admin@example.com")
	a.Fail()
	a, _ = throttle.Reserve("5.6.7.8", "admin@example.com")
	a.Succeed()

	for i := 0; i < 2; i++ {
		a, _ := throttle.Reserve("9.9.9.9", "admin@example.com")
		if a == nil {
			t.Fatalf("attempt %d after a success was blocked: the account key was not cleared", i+1)
		}
		a.Fail()
	}
}

func TestLoginLimiterCleanupDropsExpiredKeys(t *testing.T) {
	l, clock := newTestLimiter(2, time.Minute)

	if _, _, _, ok := l.reserve("ip:1.2.3.4"); !ok {
		t.Fatal("the reservation was refused")
	}
	clock.advance(2 * time.Minute)
	l.Cleanup()

	l.mu.Lock()
	remaining := len(l.keys)
	l.mu.Unlock()

	if remaining != 0 {
		t.Errorf("expected expired keys to be dropped, %d remain", remaining)
	}
}

// count is how many attempts the limiter holds for key, for the tests.
func (l *LoginLimiter) count(key string) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if el, ok := l.keys[storeKey(key)]; ok {
		return len(el.Value.(*limitedKey).times)
	}
	return 0
}

// newTestThrottle builds a throttle whose two limiters share one injected
// clock.
func newTestThrottle(clientMax, accountMax int, window time.Duration) (*Throttle, *fixedClock) {
	clock := &fixedClock{t: time.Unix(1_700_000_000, 0)}
	th := NewThrottle(clientMax, accountMax, window)
	th.client.now = clock.now
	th.account.now = clock.now
	return th, clock
}

// The old pair, Allowed and then RecordFailure, lets every goroutine of a burst
// through the check before any of them has been counted. Reserve counts in the
// same step it checks, so the limit holds however the goroutines interleave.
func TestAParallelBurstCannotExceedTheLimit(t *testing.T) {
	th := NewThrottle(10, 100, time.Minute)

	start := make(chan struct{})
	var wg sync.WaitGroup
	var passed, refused atomic.Int64
	for i := 0; i < 200; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			a, wait := th.Reserve("203.0.113.7", "owner@example.com")
			if a == nil {
				if wait <= 0 {
					t.Errorf("a refusal reported a wait of %v", wait)
				}
				refused.Add(1)
				return
			}
			a.Fail()
			passed.Add(1)
		}()
	}
	close(start)
	wg.Wait()

	if passed.Load() != 10 || refused.Load() != 190 {
		t.Errorf("passed %d, refused %d; want 10 and 190", passed.Load(), refused.Load())
	}
}

func TestASuccessClearsOnlyTheAccountKey(t *testing.T) {
	th, _ := newTestThrottle(10, 100, time.Minute)

	for i := 0; i < 9; i++ {
		a, _ := th.Reserve("X", "b@example.com")
		if a == nil {
			t.Fatalf("failure %d was refused", i+1)
		}
		a.Fail()
	}
	a, _ := th.Reserve("X", "a@example.com")
	if a == nil {
		t.Fatal("the attempt for account A was refused")
	}
	a.Succeed()

	tenth, _ := th.Reserve("X", "b@example.com")
	if tenth == nil {
		t.Fatal("the tenth attempt of client X was refused; Succeed must give back only its own reservation")
	}
	tenth.Fail()
	if again, _ := th.Reserve("X", "b@example.com"); again != nil {
		t.Error("an eleventh attempt of client X passed: Succeed cleared the client key as well")
	}

	// And what Succeed clears is the account key: five failures on account C
	// fill it, a success on C clears it.
	th2, _ := newTestThrottle(100, 5, time.Minute)
	for i := 0; i < 4; i++ {
		f, _ := th2.Reserve("Y", "c@example.com")
		f.Fail()
	}
	ok, _ := th2.Reserve("Z", "c@example.com")
	ok.Succeed()
	if th2.account.count("c@example.com") != 0 {
		t.Error("Succeed left the account key counted")
	}
	if th2.client.count("Z") != 0 {
		t.Error("Succeed kept its own client reservation")
	}
	if th2.client.count("Y") != 4 {
		t.Error("Succeed touched another client's failures")
	}
}

func TestARefundGivesBackOnlyItsOwnReservation(t *testing.T) {
	th, clock := newTestThrottle(10, 100, time.Minute)

	for i := 0; i < 3; i++ {
		a, _ := th.Reserve("X", "u@example.com")
		a.Fail()
		clock.advance(time.Second)
	}
	a, _ := th.Reserve("X", "u@example.com")
	a.Refund()
	if n := th.client.count("X"); n != 3 {
		t.Errorf("the client key holds %d entries after a refund, want 3", n)
	}

	// Settling is once only.
	a.Refund()
	a.Fail()
	a.Succeed()
	if n := th.client.count("X"); n != 3 {
		t.Errorf("settling a second time changed the client key to %d entries", n)
	}
	b, _ := th.Reserve("X", "u@example.com")
	b.Fail()
	b.Refund()
	if n := th.client.count("X"); n != 4 {
		t.Errorf("a refund after Fail took the reservation back: %d entries, want 4", n)
	}

	// An attempt never settled keeps its reservation until somebody refunds it.
	c, _ := th.Reserve("X", "u@example.com")
	if n := th.client.count("X"); n != 5 {
		t.Errorf("an unsettled attempt holds %d entries, want 5", n)
	}
	c.Refund()
	if n := th.client.count("X"); n != 4 {
		t.Errorf("after Refund %d entries, want 4", n)
	}
}

func TestAnEmptyKeyIsNotCounted(t *testing.T) {
	th, _ := newTestThrottle(1, 1, time.Minute)

	a, _ := th.Reserve("", "u@example.com")
	a.Fail()
	if th.client.count("") != 0 {
		t.Error("an empty client key was counted")
	}
	if b, _ := th.Reserve("", "u@example.com"); b != nil {
		t.Error("the account axis did not count")
	}
	c, _ := th.Reserve("X", "")
	c.Fail()
	if d, _ := th.Reserve("X", ""); d != nil {
		t.Error("the client axis did not count")
	}
	if e, _ := th.Reserve("X", "other@example.com"); e != nil {
		t.Error("client X should be full")
	}
}

func TestAnAccountAxisRefusalGivesTheClientReservationBack(t *testing.T) {
	th, _ := newTestThrottle(10, 1, time.Minute)
	a, _ := th.Reserve("X", "u@example.com")
	a.Fail()
	if b, wait := th.Reserve("X", "u@example.com"); b != nil || wait <= 0 {
		t.Fatalf("got %v, %v; want a refusal with a wait", b, wait)
	}
	if n := th.client.count("X"); n != 1 {
		t.Errorf("a refused reservation left the client key at %d entries, want 1", n)
	}
}

// A full limiter does not make room by forgetting a key that still counts:
// that key could be an account somebody is guessing at. It refuses the new key
// instead, so the memory stays bounded and no budget is handed out again.
func TestAFullLimiterRefusesANewKeyRatherThanForgetALiveOne(t *testing.T) {
	l, clock := newTestLimiter(5, time.Hour)
	l.maxKeys = 100

	for i := 0; i < 100; i++ {
		if _, _, _, ok := l.reserve(fmt.Sprintf("user%d@example.com", i)); !ok {
			t.Fatalf("reservation %d refused below the cap", i)
		}
	}
	for i := 100; i < 1000; i++ {
		if _, wait, full, ok := l.reserve(fmt.Sprintf("user%d@example.com", i)); ok || wait <= 0 || !full {
			t.Fatalf("reservation %d past the cap: ok=%v wait=%v full=%v, want a refusal with a wait, for a full table", i, ok, wait, full)
		}
	}
	l.mu.Lock()
	held, ordered := len(l.keys), l.order.Len()
	l.mu.Unlock()
	if held != 100 || ordered != 100 {
		t.Errorf("the limiter holds %d keys (%d in order), want 100", held, ordered)
	}
	if l.count("user0@example.com") != 1 {
		t.Error("the oldest key, still in its window, was forgotten to make room")
	}
	// A key already held is not new: it is still counted while the cap is full.
	if _, _, _, ok := l.reserve("user0@example.com"); !ok || l.count("user0@example.com") != 2 {
		t.Error("a key already held was refused because the limiter is full")
	}

	// Once the window has passed, the keys are swept and there is room again.
	clock.advance(time.Hour + time.Second)
	if _, _, _, ok := l.reserve("fresh@example.com"); !ok {
		t.Error("a new key was refused after every held key had left its window")
	}
}

// The account axis is keyed on whatever address is typed, so anybody
// can make fresh keys. Spending an account's budget and then filling the
// limiter with junk must not give that account a fresh budget, whether the
// junk is counted as wrong guesses or only held (a request waiting at the
// gate, then refunded as busy).
func TestAFloodOfFreshKeysDoesNotRestoreASpentAccount(t *testing.T) {
	for _, settle := range []string{"fail", "refund"} {
		t.Run(settle, func(t *testing.T) {
			th, _ := newTestThrottle(10, 100, 15*time.Minute)
			for i := 0; i < 100; i++ {
				a, _ := th.Reserve(fmt.Sprintf("203.0.113.%d", i/10), "victim@example.com")
				if a == nil {
					t.Fatalf("guess %d at the victim refused", i+1)
				}
				a.Fail()
			}
			if a, _ := th.Reserve("198.51.100.1", "victim@example.com"); a != nil {
				t.Fatal("the victim's budget is not spent")
			}

			// DefaultMaxKeys junk addresses from a thousand client keys, ten each.
			var held []*Attempt
			for i := 0; i < DefaultMaxKeys; i++ {
				a, _ := th.Reserve(fmt.Sprintf("2001:db8:%x::/64", i/10), fmt.Sprintf("junk%d@example.com", i))
				if a == nil {
					continue
				}
				if settle == "fail" {
					a.Fail()
				} else {
					held = append(held, a)
				}
			}
			for _, a := range held {
				a.Refund()
			}

			if a, wait := th.Reserve("198.51.100.2", "victim@example.com"); a != nil || wait <= 0 {
				t.Errorf("after %d junk keys the spent account could be guessed again (wait %v)", DefaultMaxKeys, wait)
			}
			th.account.mu.Lock()
			n := len(th.account.keys)
			th.account.mu.Unlock()
			if n > DefaultMaxKeys {
				t.Errorf("the account axis holds %d keys, more than its cap of %d", n, DefaultMaxKeys)
			}
		})
	}
}

func TestALongKeyIsStoredShort(t *testing.T) {
	l, _ := newTestLimiter(5, time.Hour)
	long1 := strings.Repeat("a", 10*1024)
	long2 := strings.Repeat("a", 10*1024-1) + "b"
	for _, k := range []string{long1, long2, "short@example.com", strings.Repeat("c", 64)} {
		if _, _, _, ok := l.reserve(k); !ok {
			t.Fatalf("reservation refused for a key of %d bytes", len(k))
		}
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.keys) != 4 {
		t.Errorf("%d keys held, want 4 (two long keys must stay two keys)", len(l.keys))
	}
	for k := range l.keys {
		if len(k) > 71 {
			t.Errorf("a key of %d bytes is stored", len(k))
		}
	}
	if _, ok := l.keys["short@example.com"]; !ok {
		t.Error("a short key was not stored as given")
	}
	if _, ok := l.keys[strings.Repeat("c", 64)]; !ok {
		t.Error("a key of exactly 64 bytes was not stored as given")
	}
}

func TestExpiredKeysAreSweptOnReservation(t *testing.T) {
	l, clock := newTestLimiter(5, time.Minute)
	for i := 0; i < 50; i++ {
		l.reserve(fmt.Sprintf("k%d", i))
	}
	clock.advance(2 * time.Minute)
	if _, _, _, ok := l.reserve("fresh"); !ok {
		t.Fatal("reservation refused")
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.keys) != 1 {
		t.Errorf("%d keys held after one reservation past the window, want 1", len(l.keys))
	}
}

func TestTheSecondFactorAndConfirmationHaveTheirOwnLimits(t *testing.T) {
	lt := NewLoginThrottle(10, 100, time.Minute)

	for name, th := range map[string]*Throttle{"second factor": lt.SecondFactor(), "confirmation": lt.Confirm()} {
		for i := 0; i < 5; i++ {
			a, _ := th.Reserve(fmt.Sprintf("10.0.0.%d", i), "one@example.com")
			if a == nil {
				t.Fatalf("%s: failure %d was refused", name, i+1)
			}
			a.Fail()
		}
		if a, _ := th.Reserve("10.0.0.99", "one@example.com"); a != nil {
			t.Errorf("%s: the sixth failure of one account passed", name)
		}
	}
	if a, _ := lt.login.Reserve("10.0.0.99", "one@example.com"); a == nil {
		t.Error("the second step or the confirmation used up the login's budget")
	}
}

// A throttle that keeps a budget for a client and has no account axis may make
// room for a new key by forgetting the one reserved longest ago. Refusing the
// new key would let anybody with enough
// addresses fill the table and lock every other client out for the window;
// forgetting a key can only hand that key a fresh budget, and there is no
// account whose guess budget it could reset. The login's throttles keep
// refusing (the test above).
func TestAnEvictingThrottleMakesRoomForANewClient(t *testing.T) {
	clock := &fixedClock{t: time.Unix(1_700_000_000, 0)}
	th := NewEvictingThrottle(3, time.Hour)
	th.client.now = clock.now
	th.client.maxKeys = 100

	for i := 0; i < 100; i++ {
		a, _ := th.Reserve(fmt.Sprintf("2001:db8:%x::/64", i), "")
		if a == nil {
			t.Fatalf("reservation %d refused below the cap", i)
		}
		a.Fail()
	}
	for i := 100; i < 1000; i++ {
		a, wait := th.Reserve(fmt.Sprintf("2001:db8:%x::/64", i), "")
		if a == nil {
			t.Fatalf("new client %d refused with %v while the table is full", i, wait)
		}
		a.Fail()
	}
	th.client.mu.Lock()
	held, ordered := len(th.client.keys), th.client.order.Len()
	th.client.mu.Unlock()
	if held != 100 || ordered != 100 {
		t.Errorf("the limiter holds %d keys (%d in order), want its cap of 100", held, ordered)
	}
	if th.client.count("2001:db8:0::/64") != 0 || th.client.count("2001:db8:3e7::/64") != 1 {
		t.Error("the key reserved longest ago should have gone, the newest stayed")
	}
	// A client still held is counted on as before, and its own limit holds.
	for i := 0; i < 2; i++ {
		if a, _ := th.Reserve("2001:db8:3e7::/64", ""); a == nil {
			t.Fatalf("a held client was refused below its limit at %d", i+2)
		} else {
			a.Fail()
		}
	}
	if a, wait := th.Reserve("2001:db8:3e7::/64", ""); a != nil || wait <= 0 {
		t.Errorf("the fourth from one client: %v, %v; want a refusal", a, wait)
	}
}

// In the evicting throttle a refused client is seen again, so a client that
// keeps sending keeps its key, and its refusal, however many new clients come
// A refused reservation used to leave its key
// where it was; a network at its hourly limit that went on sending drifted to
// the back, and the next new network made room by forgetting it, which handed
// it a fresh budget.
//
// The login's limiters are unchanged: there a refusal moves nothing, and the
// table never forgets a live key (TestAFullLimiterRefusesANewKeyRatherThanForgetALiveOne).
func TestAnEvictingThrottleKeepsARefusedClientThatGoesOnSending(t *testing.T) {
	clock := &fixedClock{t: time.Unix(1_700_000_000, 0)}
	th := NewEvictingThrottle(1, time.Hour)
	th.client.now = clock.now
	th.client.maxKeys = 3

	const sender = "2001:db8:5e::/64"
	reserve := func(key string) bool {
		a, _ := th.Reserve(key, "")
		if a != nil {
			a.Fail()
		}
		return a != nil
	}
	if !reserve(sender) {
		t.Fatal("the sender's first submission was refused")
	}
	clock.advance(time.Minute)
	for _, key := range []string{"2001:db8:a::/64", "2001:db8:b::/64"} {
		if !reserve(key) {
			t.Fatalf("%s refused below the cap", key)
		}
	}
	for i := 0; i < 5; i++ {
		clock.advance(time.Minute)
		if reserve(sender) {
			t.Fatalf("the sender's submission %d was taken over its limit", i+2)
		}
		// A new network comes and the table is full: one key is forgotten,
		// and it must not be the one that is still sending.
		if !reserve(fmt.Sprintf("2001:db8:%x::/64", 0x100+i)) {
			t.Fatalf("new network %d refused while the table is full", i)
		}
	}
	if th.client.count(sender) != 1 {
		t.Errorf("the sender was forgotten; it holds %d attempts", th.client.count(sender))
	}
	if reserve(sender) {
		t.Error("the sender got a fresh budget inside its hour")
	}

	// The login's limiter: a refused key keeps its place at the back.
	login := NewThrottle(1, 100, time.Hour)
	login.client.now = clock.now
	for _, key := range []string{"198.51.100.1", "198.51.100.2"} {
		if a, _ := login.Reserve(key, ""); a == nil {
			t.Fatalf("%s refused below its limit", key)
		} else {
			a.Fail()
		}
	}
	if a, _ := login.Reserve("198.51.100.1", ""); a != nil {
		t.Fatal("the login took a second attempt over its limit")
	}
	login.client.mu.Lock()
	back := login.client.order.Back().Value.(*limitedKey).key
	login.client.mu.Unlock()
	if back != "198.51.100.1" {
		t.Errorf("a refusal moved the login's key: %s is at the back", back)
	}
}

// An evicting throttle has no account axis. Asking it how long to wait asks
// that axis as well, with a limit of zero and nothing recorded.
func TestAnEvictingThrottleSaysHowLongToWait(t *testing.T) {
	th := NewEvictingThrottle(1, time.Hour)
	if wait := th.RetryAfter("192.0.2.1", ""); wait != 0 {
		t.Errorf("before any attempt: wait %v, want none", wait)
	}
	a, _ := th.Reserve("192.0.2.1", "")
	if a == nil {
		t.Fatal("the first attempt was refused")
	}
	a.Fail()
	if wait := th.RetryAfter("192.0.2.1", ""); wait <= 59*time.Minute || wait > time.Hour {
		t.Errorf("when full: wait %v, want about an hour", wait)
	}
}

// A key at its own limit is not refused because the table is full, and the
// limiter says which of the two it was: only the latter may be got round.
func TestALimiterSaysWhetherItsTableOrTheKeyIsFull(t *testing.T) {
	l, _ := newTestLimiter(1, time.Hour)
	l.maxKeys = 1
	l.reserve("one")
	if _, _, full, ok := l.reserve("one"); ok || full {
		t.Errorf("a key at its limit: ok=%v full=%v, want a refusal that is not about the table", ok, full)
	}
	if _, _, full, ok := l.reserve("two"); ok || !full {
		t.Errorf("a new key in a full table: ok=%v full=%v, want a refusal about the table", ok, full)
	}
}

// newSmallLoginThrottle builds the login throttles with tables of maxKeys keys.
func newSmallLoginThrottle(clientMax, accountMax, maxKeys int) *LoginThrottle {
	lt := NewLoginThrottle(clientMax, accountMax, time.Hour)
	for _, th := range []*Throttle{lt.login, lt.secondFactor, lt.pending, lt.confirm} {
		th.client.maxKeys = maxKeys
		th.account.maxKeys = maxKeys
	}
	lt.unknown.maxKeys = maxKeys
	return lt
}

// failLogin reserves one attempt at the login and keeps it, as a wrong password
// does. It reports whether there was room.
func failLogin(lt *LoginThrottle, client string, accountID int64, address string) bool {
	a, _ := lt.ReserveLogin(client, accountID, address)
	if a != nil {
		a.Fail()
	}
	return a != nil
}

// A table full of client addresses refuses nobody who has an account to answer
// for: the account's own limit decides, and it holds.
func TestAFullClientTableHoldsANewClientToTheAccountLimit(t *testing.T) {
	const tableSize = 5
	lt := newSmallLoginThrottle(3, 100, tableSize)

	const attacker = "203.0.113.1"
	for i := range 3 {
		if !failLogin(lt, attacker, 0, "ghost@example.com") {
			t.Fatalf("failure %d was refused", i+1)
		}
	}
	for i := 1; i < tableSize; i++ {
		failLogin(lt, fmt.Sprintf("198.51.100.%d", i), 0, "ghost@example.com")
	}
	if n := len(lt.login.client.keys); n != tableSize {
		t.Fatalf("the client table holds %d keys, want it full at %d", n, tableSize)
	}

	if failLogin(lt, attacker, 7, "owner@example.com") {
		t.Error("a client at its own limit was let through because the table is full")
	}
	for i := range 100 {
		if !failLogin(lt, fmt.Sprintf("new-client-%d", i), 7, "owner@example.com") {
			t.Fatalf("guess %d of a new client at the account was refused with the client table full", i+1)
		}
	}
	a, wait := lt.ReserveLogin("one-more-client", 7, "owner@example.com")
	if a != nil || wait <= 0 {
		t.Errorf("the 101st guess at one account: %v, %v; want a refusal with a wait", a, wait)
	}

	// With no account key at all there is nothing left to limit it by.
	if failLogin(lt, "another-new-client", 0, "") {
		t.Error("an attempt without an account key was taken with the client table full")
	}
}

// Invented addresses are counted apart and make room for each other, so however
// many are typed, an account that exists is neither crowded out nor forgotten.
func TestAFloodOfUnknownAddressesLeavesTheKnownAccountsAlone(t *testing.T) {
	const tableSize = 5
	lt := newSmallLoginThrottle(3, 10, tableSize)

	// One account whose budget is spent before the flood.
	for i := range 10 {
		if !failLogin(lt, fmt.Sprintf("spender-%d", i), 1, "spent@example.com") {
			t.Fatalf("guess %d at the spent account was refused", i+1)
		}
	}
	for i := range 3 * tableSize {
		if !failLogin(lt, fmt.Sprintf("flood-%d", i), 0, fmt.Sprintf("junk%d@example.com", i)) {
			t.Fatalf("unknown address %d was refused", i+1)
		}
	}
	if n := len(lt.unknown.keys); n != tableSize {
		t.Errorf("the limiter of unknown addresses holds %d keys, want its cap of %d", n, tableSize)
	}
	if n := len(lt.login.account.keys); n != 1 {
		t.Errorf("the limiter of known accounts holds %d keys, want only the one account", n)
	}
	if !failLogin(lt, "a-fresh-client", 2, "owner@example.com") {
		t.Error("a known account was refused after the flood")
	}
	if failLogin(lt, "another-fresh-client", 1, "spent@example.com") {
		t.Error("the flood gave an account with a spent budget a fresh one")
	}
}

// The key of an unknown address is the address in lower case, and a right
// password clears the key of the limiter the attempt was counted in.
func TestReserveLoginCountsAnAddressWhateverItsCase(t *testing.T) {
	lt := newSmallLoginThrottle(100, 2, 100)

	failLogin(lt, "a", 0, "Ghost@Example.com")
	failLogin(lt, "b", 0, "ghost@example.com")
	if failLogin(lt, "c", 0, "GHOST@example.com") {
		t.Error("another spelling of one address had a budget of its own")
	}

	lt = newSmallLoginThrottle(100, 2, 100)
	failLogin(lt, "a", 7, "owner@example.com")
	a, _ := lt.ReserveLogin("b", 7, "owner@example.com")
	a.Succeed()
	if n := lt.login.account.count("7"); n != 0 {
		t.Errorf("after a success the account still counts %d attempts", n)
	}
}

// The second step and the confirmation count their account on the id of an
// account that exists; a full table of clients leaves that limit to decide.
func TestAFullClientTableLeavesTheConfirmationToTheAccountLimit(t *testing.T) {
	lt := newSmallLoginThrottle(10, 100, 3)
	for name, th := range map[string]*Throttle{"second factor": lt.SecondFactor(), "confirmation": lt.Confirm()} {
		for i := range 3 {
			a, _ := th.Reserve(fmt.Sprintf("10.0.0.%d", i), "99")
			a.Fail()
		}
		for i := range 5 {
			a, _ := th.Reserve(fmt.Sprintf("10.0.1.%d", i), "1")
			if a == nil {
				t.Fatalf("%s: failure %d of a new client was refused with the client table full", name, i+1)
			}
			a.Fail()
		}
		if a, _ := th.Reserve("10.0.2.1", "1"); a != nil {
			t.Errorf("%s: the sixth failure of one account passed", name)
		}
	}
}

// Every right password mints a nonce, so the table of pending sign-ins can
// fill. It makes room instead of refusing everybody's second step.
func TestAFullTableOfPendingSignInsMakesRoom(t *testing.T) {
	lt := newSmallLoginThrottle(10, 100, 3)
	guess := func(nonce string) bool {
		a, _ := lt.PendingSignIn().Reserve("", nonce)
		if a != nil {
			a.Fail()
		}
		return a != nil
	}
	for i := range 3 {
		guess(fmt.Sprintf("nonce-%d", i))
	}
	if !guess("a new nonce") {
		t.Fatal("a new pending sign-in was refused because the table is full")
	}
	for i := 1; i < PendingSecondFactorFailures; i++ {
		guess("a new nonce")
	}
	if guess("a new nonce") {
		t.Error("a nonce with three wrong codes was given a fourth")
	}
}
