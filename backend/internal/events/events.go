// Package events fans change hints out to connected clients; a slow client never blocks the service that publishes.
package events

import (
	"sync"
	"time"
)

const (
	Downloads = "downloads"
	Torrents  = "torrents"
	Movies    = "movies"
	TV        = "tv"
	Music     = "music"
	Subtitles       = "subtitles"
	Requests        = "requests"
	Recommendations = "recommendations"
	Alerts          = "alerts"
	Updates   = "updates"
	Progress  = "progress"
	Resync    = "resync"
	// Account and SignedOut are written by each stream itself when its credential's recheck finds a change.
	Account   = "account"
	SignedOut = "signed-out"

	buffer           = 64
	progressInterval = time.Second
)

// Event tells a client to refetch Topic, or only the item ID when one is given.
type Event struct {
	Topic string
	Data  any
}

type Item struct {
	ID string `json:"id,omitempty"`
}

// Transfer is the live state of one Usenet download or torrent; Topic names its queue.
type Transfer struct {
	Topic            string  `json:"topic"`
	ID               string  `json:"id"`
	State            string  `json:"state"`
	Percent          float64 `json:"percent"`
	BytesPerSecond   int64   `json:"bytesPerSecond"`
	RemainingSeconds int64   `json:"remainingSeconds"`
	// Step names the work on a download beyond fetching it, and StepPercent how much of it is done once that is known.
	Step        string `json:"step,omitempty"`
	StepPercent *int   `json:"stepPercent,omitempty"`
	*TorrentFigures
}

// TorrentFigures are a torrent's swarm and upload figures; Usenet transfers leave them out.
type TorrentFigures struct {
	UploadBytesPerSecond int64 `json:"uploadBytesPerSecond"`
	Uploaded             int64 `json:"uploaded"`
	Peers                int   `json:"peers"`
	Seeds                int   `json:"seeds"`
	SeedingSeconds       int64 `json:"seedingSeconds"`
}

// Update is the live state of an in-app native update.
type Update struct {
	Stage         string `json:"stage"`
	TargetVersion string `json:"targetVersion,omitempty"`
	FromVersion   string `json:"fromVersion,omitempty"`
	BackupID      string `json:"backupId,omitempty"`
	Message       string `json:"message,omitempty"`
}

// Queue names the topic of a download job's transfer list, so library changes that move its link reach that list.
func Queue(protocol string) string {
	if protocol == "torrent" {
		return Torrents
	}
	return Downloads
}

// Client receives events in a bounded buffer; Behind fires once when that buffer overflowed.
type Client struct {
	Events chan Event
	Behind chan struct{}
	Done   chan struct{}
	once   sync.Once
}

var hub = struct {
	sync.Mutex
	clients map[*Client]struct{}
	sent    map[string]time.Time
	pending map[string]Transfer
}{clients: map[*Client]struct{}{}, sent: map[string]time.Time{}, pending: map[string]Transfer{}}

func Subscribe() *Client {
	client := &Client{Events: make(chan Event, buffer), Behind: make(chan struct{}, 1), Done: make(chan struct{})}
	hub.Lock()
	hub.clients[client] = struct{}{}
	hub.Unlock()
	return client
}

func (c *Client) Close() {
	hub.Lock()
	delete(hub.clients, c)
	hub.Unlock()
	c.once.Do(func() { close(c.Done) })
}

// Disconnect ends every open stream, so a server shutdown does not wait for them.
func Disconnect() {
	hub.Lock()
	clients := hub.clients
	hub.clients = map[*Client]struct{}{}
	hub.Unlock()
	for client := range clients {
		client.once.Do(func() { close(client.Done) })
	}
}

// Publish hints that a topic, or one item in it when id is set, changed; it drops that item's progress still waiting to be sent.
func Publish(topic, id string) {
	hub.Lock()
	defer hub.Unlock()
	delete(hub.sent, topic+"/"+id)
	delete(hub.pending, topic+"/"+id)
	send(Event{Topic: topic, Data: Item{ID: id}})
}

// PublishUpdate sends an in-app native update stage transition immediately.
func PublishUpdate(status Update) {
	hub.Lock()
	defer hub.Unlock()
	send(Event{Topic: Updates, Data: status})
}

// Report sends a transfer's progress at most once per interval; the newest update waits for the interval to end rather than being lost.
func Report(transfer Transfer) {
	key := transfer.Topic + "/" + transfer.ID
	hub.Lock()
	defer hub.Unlock()
	wait := progressInterval - time.Since(hub.sent[key])
	if _, waiting := hub.pending[key]; !waiting && wait > 0 {
		time.AfterFunc(wait, func() {
			hub.Lock()
			defer hub.Unlock()
			if latest, ok := hub.pending[key]; ok {
				delete(hub.pending, key)
				hub.sent[key] = time.Now()
				send(Event{Topic: Progress, Data: latest})
			}
		})
	}
	if wait > 0 {
		hub.pending[key] = transfer
		return
	}
	hub.sent[key] = time.Now()
	send(Event{Topic: Progress, Data: transfer})
}

func send(event Event) {
	for client := range hub.clients {
		select {
		case client.Events <- event:
		default:
			select {
			case client.Behind <- struct{}{}:
			default:
			}
		}
	}
}
