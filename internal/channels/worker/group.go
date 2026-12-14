package worker

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	ch "github.com/everstacklabs/everstack/internal/channels"
	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
)

// A configuration keeps the same lock across edits. Quarantine and RPC
// keys change with the revision. Event IDs survive both edits and failover.
const leaseTTL = 12 * time.Second
const maxFailures = 5

type binding struct {
	key, version, token string
	box                 cipher.AEAD
}

func bind(group string, cfg ch.ConnectorConfig) binding {
	key := fmt.Sprintf("evs:channels:{%x}", sha256.Sum256([]byte(group+"\x00"+cfg.TenantID+"\x00"+cfg.ID)))
	version := fmt.Sprintf("%d:", cfg.Revision)
	secret, _ := json.Marshal(cfg.Credentials)
	digest := sha256.Sum256(append([]byte(key+version), secret...))
	block, _ := aes.NewCipher(digest[:])
	box, _ := cipher.NewGCMWithRandomNonce(block)
	return binding{key, version, version + uuid.NewString(), box}
}

var renew = redis.NewScript(`
 if redis.call('get',KEYS[1])~=ARGV[1] then return 0 end
 redis.call('pexpire',KEYS[1],ARGV[2])
 if ARGV[3]=='connected' then redis.call('psetex',KEYS[2],ARGV[2],ARGV[1]) end
 return 1`)

var release = redis.NewScript(`
 if redis.call('get',KEYS[1])~=ARGV[1] then return 0 end
 if ARGV[2]=='permanent' then redis.call('set',KEYS[3],ARGV[3],'EX',86400)
 elseif ARGV[2]=='failed' then
   local n=redis.call('incr',KEYS[3])
   redis.call('expire',KEYS[3],n>=tonumber(ARGV[3]) and 86400 or 120)
 end
 redis.call('del',KEYS[1],KEYS[2])
 return 1`)

// Acquiring a lease and reading the failure budget must be atomic. A
// standby cannot squeeze in between a terminal rejection and quarantine.
var claim = redis.NewScript(`
 if tonumber(redis.call("get",KEYS[3]) or 0)>=tonumber(ARGV[3]) then return -1 end
 if redis.call("set",KEYS[1],ARGV[1],"NX","PX",ARGV[2]) then
   redis.call("del",KEYS[2])
   return 1
 end
 local token=redis.call("get",KEYS[2])
 if token and string.sub(token,1,#ARGV[4])==ARGV[4] and redis.call("get",KEYS[1])==token then return 2 end
 return 0`)

func (c *connector) coordinate(ctx context.Context) error {
	r := c.s.Redis
	if r == nil {
		return ch.ErrConnectorDependency
	}
	b := c.binding
	keys := []string{b.key, b.key + ":ready", b.key + ":fail:" + b.version}
	for ctx.Err() == nil {
		check, done := context.WithTimeout(ctx, 2*time.Second)
		state, err := claim.Run(check, r, keys, b.token, leaseTTL.Milliseconds(), maxFailures, b.version).Int()
		done()
		if err != nil {
			return ch.ErrConnectorDependency
		}
		c.mu.Lock()
		c.status = ch.StatusConnecting
		if state == 2 {
			c.status = ch.StatusConnected
		}
		c.mu.Unlock()
		switch state {
		case -1:
			return ch.ErrConnectorConfig
		case 1:
			return c.own(ctx)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

func (c *connector) own(parent context.Context) (err error) {
	b := c.binding
	r := c.s.Redis
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	keys := []string{b.key, b.key + ":ready", b.key + ":fail:" + b.version}
	started := time.Now()
	defer func() {
		outcome := ""
		if parent.Err() == nil && !errors.Is(err, ch.ErrConnectorDependency) {
			if errors.Is(err, ch.ErrConnectorConfig) {
				outcome = "permanent"
			} else if time.Since(started) < 30*time.Second {
				outcome = "failed"
			}
		}
		cleanup, done := context.WithTimeout(context.Background(), 2*time.Second)
		defer done()
		_ = release.Run(cleanup, r, keys, b.token, outcome, maxFailures).Err()
	}()
	subscription := r.Subscribe(ctx, b.key+":rpc:"+b.token)
	defer subscription.Close()
	handshake, done := context.WithTimeout(ctx, 3*time.Second)
	_, err = subscription.ReceiveTimeout(handshake, 3*time.Second)
	done()
	if err != nil {
		return ch.ErrConnectorDependency
	}
	go c.listen(ctx, subscription.Channel(), cancel)
	go func() {
		defer cancel()
		for {
			check, done := context.WithTimeout(ctx, 2*time.Second)
			ok, err := renew.Run(check, r, keys[:2], b.token, leaseTTL.Milliseconds(), string(c.Status())).Int()
			done()
			if err != nil || ok != 1 {
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(2 * time.Second):
			}
		}
	}()
	err = c.run(ctx)
	if ctx.Err() != nil && parent.Err() == nil {
		return ch.ErrConnectorDependency
	}
	return err
}

// Fence both callbacks and sends at the current owner. Record only hashed
// provider event identifiers. No message bodies or credentials are persisted.
var accept = redis.NewScript(`
 if redis.call('get',KEYS[1])~=ARGV[1] then return -1 end
 if #KEYS==1 then return 1 end
 if redis.call('set',KEYS[2],'1','NX','EX',86400) then return 1 end
 return 0`)

func (c *connector) allow(ctx context.Context, event string) (bool, error) {
	b := c.binding
	if c.s.Group == "" {
		if event == "" {
			return true, nil
		}
		c.s.mu.Lock()
		defer c.s.mu.Unlock()
		if c.s.events == nil {
			c.s.events = make(map[string]time.Time)
		}
		id := fmt.Sprintf("%x", sha256.Sum256([]byte(b.key+event)))
		now := time.Now()
		if c.s.events[id].After(now) {
			return false, nil
		}
		if len(c.s.events) >= 16384 {
			for k, v := range c.s.events {
				if !v.After(now) {
					delete(c.s.events, k)
				}
			}
			if len(c.s.events) >= 16384 {
				return false, errUnavailable
			}
		}
		c.s.events[id] = now.Add(10 * time.Minute)
		return true, nil
	}
	if c.s.Redis == nil {
		return false, errUnavailable
	}
	keys := []string{b.key}
	if event != "" {
		keys = append(keys, fmt.Sprintf("%s:event:%x", b.key, sha256.Sum256([]byte(event))))
	}
	ctx, done := context.WithTimeout(ctx, 2*time.Second)
	defer done()
	n, err := accept.Run(ctx, c.s.Redis, keys, b.token).Int()
	if err != nil || n < 0 {
		return false, errUnavailable
	}
	return n == 1, nil
}

// Messages are ephemeral and authenticated with the configuration's
// credentials. A caller never retries an ambiguous send after a handoff.
type envelope struct {
	ID      string
	Expires int64
	Call    request
}

func (b binding) seal(topic string, v any) ([]byte, error) {
	data, err := json.Marshal(v)
	if err != nil || len(data) > frameLimit {
		return nil, errUnavailable
	}
	return b.box.Seal(nil, nil, data, []byte(topic)), nil
}
func (b binding) decode(topic, payload string, v any) bool {
	if len(payload) > frameLimit+b.box.Overhead() {
		return false
	}
	data, err := b.box.Open(nil, nil, []byte(payload), []byte(topic))
	return err == nil && json.Unmarshal(data, v) == nil
}

func (c *connector) forward(ctx context.Context, q request) result {
	bad := failure(errUnavailable)
	b := c.binding
	r := c.s.Redis
	if c.s.Group == "" || r == nil {
		return bad
	}
	token, err := r.Get(ctx, b.key+":ready").Result()
	if err != nil || !strings.HasPrefix(token, b.version) || token == b.token {
		return bad
	}
	topic := b.key + ":rpc:" + token
	deadline, _ := ctx.Deadline()
	req := envelope{uuid.NewString(), deadline.UnixMilli(), q}
	reply := b.key + ":reply:" + req.ID
	data, err := b.seal(topic, req)
	if err != nil {
		return bad
	}
	sub := r.Subscribe(ctx, reply)
	defer sub.Close()
	if _, err := sub.ReceiveTimeout(ctx, min(3*time.Second, time.Until(deadline))); err != nil {
		return bad
	}
	if n, err := r.Publish(ctx, topic, data).Result(); err != nil || n != 1 {
		return bad
	}
	select {
	case <-ctx.Done():
		return bad
	case msg := <-sub.Channel():
		var res result
		if msg == nil || !b.decode(reply, msg.Payload, &res) {
			return bad
		}
		return res
	}
}

func (c *connector) listen(ctx context.Context, messages <-chan *redis.Message, cancel context.CancelFunc) {
	defer cancel()
	slots := make(chan struct{}, 16)
	for {
		select {
		case <-ctx.Done():
			return
		case m := <-messages:
			if m == nil {
				return
			}
			var req envelope
			if !c.binding.decode(m.Channel, m.Payload, &req) || time.Now().UnixMilli() >= req.Expires {
				continue
			}
			select {
			case slots <- struct{}{}:
			default:
				continue
			}
			go func() {
				defer func() { <-slots }()
				callCtx, done := context.WithDeadline(ctx, time.UnixMilli(req.Expires))
				defer done()
				res := failure(errUnavailable)
				switch req.Call.Op {
				case "send", "edit", "typing", "history", "list":
					if ok, _ := c.allow(callCtx, "rpc:"+req.ID); ok {
						res = c.local(callCtx, req.Call)
					}
				}
				topic := c.binding.key + ":reply:" + req.ID
				if data, err := c.binding.seal(topic, res); err == nil {
					_ = c.s.Redis.Publish(callCtx, topic, data).Err()
				}
			}()
		}
	}
}
