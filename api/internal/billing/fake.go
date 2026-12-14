package billing

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strconv"
	"sync"
	"time"
)

// Fake is a payment provider that lives in memory, for tests here and in
// apiv1. It keeps one subscription per customer, which a test sets to play
// what the customer did at the provider, and records what was asked of it.
// Events are checked and read exactly as Stripe's are (ParseStripeEvent), so
// a test sends the real payload shapes with a real signature.
type Fake struct {
	mu sync.Mutex
	// Secret signs the events ParseEvent accepts.
	Secret string
	// Subs is each customer's subscription; none means the customer has none.
	Subs map[string]*Subscription
	// Err, when set, fails every call that talks to the provider.
	Err error
	// PriceErr is what VerifyPrices answers.
	PriceErr error
	// OnSubscription runs before each Subscription call, to play something
	// happening at the provider meanwhile.
	OnSubscription func(customerRef string)

	Checkouts []CheckoutRequest
	Portals   []string // "customer return-url"
	Reads     []string // customers whose subscription was read
	Customers map[int32]string
}

// NewFake returns a Fake that signs with secret.
func NewFake(secret string) *Fake {
	return &Fake{Secret: secret, Subs: map[string]*Subscription{}, Customers: map[int32]string{}}
}

// FakeCustomerRef is the customer a Fake makes for an account.
func FakeCustomerRef(accountID int32) string { return "cus_test_" + strconv.Itoa(int(accountID)) }

func (f *Fake) Customer(_ context.Context, accountID int32, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	ref := FakeCustomerRef(accountID)
	f.Customers[accountID] = ref
	return ref, nil
}

func (f *Fake) Checkout(_ context.Context, req CheckoutRequest) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	f.Checkouts = append(f.Checkouts, req)
	return fmt.Sprintf("https://pay.example.test/checkout/%d", len(f.Checkouts)), nil
}

func (f *Fake) Portal(_ context.Context, customerRef, returnURL string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return "", f.Err
	}
	f.Portals = append(f.Portals, customerRef+" "+returnURL)
	return "https://pay.example.test/portal/" + customerRef, nil
}

func (f *Fake) Subscription(_ context.Context, customerRef string) (*Subscription, error) {
	if f.OnSubscription != nil {
		f.OnSubscription(customerRef)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Err != nil {
		return nil, f.Err
	}
	f.Reads = append(f.Reads, customerRef)
	sub := f.Subs[customerRef]
	if sub == nil {
		return nil, nil
	}
	cp := *sub
	if cp.CustomerRef == "" {
		cp.CustomerRef = customerRef
	}
	return &cp, nil
}

// Set puts a customer's subscription in a state.
func (f *Fake) Set(customerRef string, sub *Subscription) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.Subs[customerRef] = sub
}

// Calls is how many times the provider was asked for a subscription.
func (f *Fake) Calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.Reads)
}

func (f *Fake) ParseEvent(payload []byte, signature string, now time.Time) (Event, error) {
	return ParseStripeEvent(payload, signature, f.Secret, now)
}

func (f *Fake) VerifyPrices(context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.PriceErr
}

// SetPriceErr changes what VerifyPrices answers while something may be
// calling it.
func (f *Fake) SetPriceErr(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.PriceErr = err
}

// ReadyFake is a Payments over a Fake whose prices have been checked: card
// payment switched on, for tests.
func ReadyFake(f *Fake) *Payments {
	p := &Payments{Provider: f}
	p.ready.Store(true)
	return p
}

// SignStripePayload is the Stripe-Signature header for payload at time t
// under secret: what Stripe itself would send. For tests.
func SignStripePayload(payload []byte, secret string, t time.Time) string {
	stamp := strconv.FormatInt(t.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(stamp + "."))
	mac.Write(payload)
	return "t=" + stamp + ",v1=" + hex.EncodeToString(mac.Sum(nil))
}
