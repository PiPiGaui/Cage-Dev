// Package cagemobile exposes the native signing and foreground connection API
// to generated Java and Objective-C code. gomobile's generated module must be
// able to import this public package; the implementation stays internal.
package cagemobile

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"time"

	"github.com/sylvinus/agent-vm/internal/mobilelink"
	"github.com/sylvinus/agent-vm/internal/mobilelink/nativeclient"
)

func DefaultRelay() string { return mobilelink.OfficialRelay }

type DeviceSigner interface {
	PublicKeyDER() ([]byte, error)
	SignSHA256(digest []byte) ([]byte, error)
}

func Fingerprint(device DeviceSigner) (string, error) { return nativeclient.Fingerprint(device) }

type Client struct{ native *nativeclient.Client }

func Open(relayOrigin, roomID, clientToken, trustedHostPin string, device DeviceSigner) (*Client, error) {
	client, err := nativeclient.Open(relayOrigin, roomID, clientToken, trustedHostPin, device)
	if err != nil {
		return nil, err
	}
	return &Client{native: client}, nil
}

func OpenSaved(relayOrigin, lookupToken, trustedHostPin string, device DeviceSigner) (*Client, error) {
	client, err := nativeclient.OpenSaved(relayOrigin, lookupToken, trustedHostPin, device)
	if err != nil {
		return nil, err
	}
	return &Client{native: client}, nil
}

// SavedAttempt is a single cancellable saved-host lookup and handshake.
// Canceling after Open succeeds does not close the returned connection.
type SavedAttempt struct {
	ctx     context.Context
	cancel  context.CancelFunc
	started atomic.Bool
	failure atomic.Value // fixed stage string, published once after Open fails
}

func NewSavedAttempt() *SavedAttempt {
	ctx, cancel := context.WithCancel(context.Background())
	return &SavedAttempt{ctx: ctx, cancel: cancel}
}

func (a *SavedAttempt) Open(relayOrigin, lookupToken, trustedHostPin string, device DeviceSigner) (*Client, error) {
	if a == nil || a.ctx == nil || !a.started.CompareAndSwap(false, true) {
		return nil, errors.New("saved connection attempt is unavailable")
	}
	defer a.cancel()
	client, err := nativeclient.OpenSavedContext(a.ctx, relayOrigin, lookupToken, trustedHostPin, device)
	if err != nil {
		if a.ctx.Err() == nil {
			a.failure.Store(mobilelink.SavedFailureStage(err))
		}
		return nil, err
	}
	return &Client{native: client}, nil
}

// FailureStage describes the failed Open without disclosing endpoint details.
// Empty means cancellation or insufficient evidence to identify the failure.
func (a *SavedAttempt) FailureStage() string {
	stage, _ := a.failure.Load().(string)
	return stage
}

func (a *SavedAttempt) Cancel() {
	if a != nil && a.cancel != nil {
		a.cancel()
	}
}

func (c *Client) NetworkChanged()                          { c.native.NetworkChanged() }
func (c *Client) StartUI(directory string) (string, error) { return c.native.StartUI(directory) }
func (c *Client) Suspend()                                 { c.native.Suspend() }
func (c *Client) Resume() bool                             { return c.native.Resume() }
func (c *Client) Close() error                             { return c.native.Close() }

// ReportDevice is optional metadata for the desktop pairing card. An older host
// can refuse the operation without preventing the phone from opening its UI.
func (c *Client) ReportDevice(platform, model string) {
	body, _ := json.Marshal(mobilelink.DeviceInfo{Platform: platform, Model: mobilelink.DeviceModel(platform, model)})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = c.native.Do(ctx, "POST", "/api/mobile/device", body)
}

func Pair(code, relay string, device DeviceSigner) (string, error) {
	pin, err := Fingerprint(device)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	return mobilelink.RedeemPair(ctx, code, relay, pin)
}
