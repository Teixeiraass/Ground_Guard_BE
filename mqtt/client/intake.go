package client

import (
	"hash/fnv"
	"log"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/time/rate"
)

// Messages from devices are untrusted input. Without a limit, one device
// (or anyone holding a device credential) publishing in a loop makes the
// API start a goroutine and a database write per message until the
// connection pool and the memory are gone. The intake puts three bounds on
// that: how big a message may be, how fast one topic may talk, and how much
// work may be waiting at once. What exceeds them is dropped, never queued.
const (
	// maxPayloadBytes is far above any real telemetry, state or event.
	maxPayloadBytes = 8 * 1024

	intakeWorkers   = 16
	intakeQueueSize = 512

	// Per topic (so per device and channel). Real devices report every few
	// seconds; the burst covers a reconnect flushing its backlog.
	perTopicRate  = rate.Limit(5)
	perTopicBurst = 30

	limiterIdleTTL  = 10 * time.Minute
	dropLogInterval = 30 * time.Second

	// criticalWait is how long a full queue may hold up a state or event
	// message before it is dropped. Those carry command acks and "valve
	// closed" reports: losing one leaves an irrigation shown as running.
	// Telemetry is replaced by the next reading, so it is dropped at once.
	criticalWait = 2 * time.Second
)

type job struct {
	handler MessageHandler
	topic   string
	payload []byte
}

type topicLimiter struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// intake dispatches broker messages to handlers through a bounded pool.
// Each device's messages always go to the same worker, in arrival order:
// with one shared queue a "STOP ack" and the "not irrigating" state that
// precedes it could be handled out of order by two workers.
type intake struct {
	shards []chan job

	mu       sync.Mutex
	limiters map[string]*topicLimiter

	dropped     atomic.Int64
	lastDropLog atomic.Int64

	now func() time.Time
}

func newIntake(workers, queueSize int) *intake {
	if workers < 1 {
		workers = 1
	}
	perShard := queueSize / workers
	if perShard < 1 {
		perShard = 1
	}
	in := &intake{
		shards:   make([]chan job, workers),
		limiters: map[string]*topicLimiter{},
		now:      time.Now,
	}
	for i := range in.shards {
		in.shards[i] = make(chan job, perShard)
		go in.work(in.shards[i])
	}
	go in.sweep()
	return in
}

func (in *intake) work(queue chan job) {
	for j := range queue {
		in.run(j)
	}
}

// shardFor keys on the device ("<prefix>/devices/<UID>/<channel>"), so all
// channels of one device share a worker; other topics key on themselves.
func (in *intake) shardFor(topic string) chan job {
	key := topic
	if _, rest, ok := strings.Cut(topic, "/devices/"); ok {
		if uid, _, ok := strings.Cut(rest, "/"); ok {
			key = uid
		}
	}
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	return in.shards[h.Sum32()%uint32(len(in.shards))]
}

func isCritical(topic string) bool {
	return strings.HasSuffix(topic, "/state") || strings.HasSuffix(topic, "/events")
}

// run isolates a handler panic: malformed device input must cost one
// message, not a worker.
func (in *intake) run(j job) {
	defer func() {
		if r := recover(); r != nil {
			log.Printf("mqtt handler panic on %s: %v", j.topic, r)
		}
	}()
	j.handler(j.topic, j.payload)
}

// dispatch returns false when the message was dropped.
func (in *intake) dispatch(handler MessageHandler, topic string, payload []byte) bool {
	// Broker control traffic (the credential manager's replies) is the
	// API's own conversation with the broker: never limited.
	if !strings.HasPrefix(topic, "$") {
		if len(payload) > maxPayloadBytes || !in.allow(topic) {
			in.drop()
			return false
		}
	}

	queue := in.shardFor(topic)
	j := job{handler: handler, topic: topic, payload: payload}
	select {
	case queue <- j:
		return true
	default:
	}
	if isCritical(topic) {
		timer := time.NewTimer(criticalWait)
		defer timer.Stop()
		select {
		case queue <- j:
			return true
		case <-timer.C:
		}
	}
	in.drop()
	return false
}

func (in *intake) allow(topic string) bool {
	now := in.now()
	in.mu.Lock()
	entry, ok := in.limiters[topic]
	if !ok {
		entry = &topicLimiter{limiter: rate.NewLimiter(perTopicRate, perTopicBurst)}
		in.limiters[topic] = entry
	}
	entry.lastSeen = now
	in.mu.Unlock()
	return entry.limiter.AllowN(now, 1)
}

func (in *intake) drop() {
	total := in.dropped.Add(1)
	now := in.now().UnixNano()
	last := in.lastDropLog.Load()
	if now-last > int64(dropLogInterval) && in.lastDropLog.CompareAndSwap(last, now) {
		log.Printf("mqtt intake: dropping device messages (too large, too fast or queue full); %d dropped so far", total)
	}
}

// sweep forgets topics that went quiet, so the limiter map can't grow
// without bound either.
func (in *intake) sweep() {
	ticker := time.NewTicker(limiterIdleTTL / 2)
	defer ticker.Stop()
	for range ticker.C {
		in.evictIdle()
	}
}

func (in *intake) evictIdle() {
	cutoff := in.now().Add(-limiterIdleTTL)
	in.mu.Lock()
	for topic, entry := range in.limiters {
		if entry.lastSeen.Before(cutoff) {
			delete(in.limiters, topic)
		}
	}
	in.mu.Unlock()
}
