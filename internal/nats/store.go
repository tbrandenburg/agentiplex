// Package nats owns broker lifecycle and resource provisioning.
package nats

import (
	"errors"
	"fmt"
	"github.com/tbrandenburg/agentiplex/internal/security"
	"net/url"
	"strings"
	"time"

	"github.com/nats-io/nats-server/v2/server"
	nc "github.com/nats-io/nats.go"
)

// A pool may have several independent active recipients. A direct mailbox
// has one outstanding item, including its accepted-task observation.
const poolAckPending = 64

type Store struct {
	Conn         *nc.Conn
	JS           nc.JetStreamContext
	Registry     nc.KeyValue
	Deliveries   nc.KeyValue
	Collections  nc.KeyValue
	State        nc.KeyValue
	PoolStream   string
	PoolPrefix   string
	WorkStream   string
	WorkPrefix   string
	EventSubject string
	EventStream  string
	embedded     *server.Server
}

type AuthConfig struct{ TokenFile, CredentialsFile, CAFile string }

func Open(mode, brokerURL, storage, namespace string, replicas int, timeout, syncEvery time.Duration, auth ...AuthConfig) (_ *Store, err error) {
	s := &Store{}
	var a AuthConfig
	if len(auth) > 0 {
		a = auth[0]
	}
	if a.TokenFile != "" && a.CredentialsFile != "" {
		return nil, errors.New("choose either NATS token or credentials file")
	}
	if mode == "embedded" && (a != (AuthConfig{})) {
		return nil, errors.New("external broker authentication settings require external mode")
	}
	defer func() {
		if err != nil {
			s.Close()
		}
	}()
	if mode == "embedded" {
		// Acknowledged writes are fsynced unless an interval is explicitly configured.
		s.embedded, err = server.NewServer(&server.Options{
			Host: "127.0.0.1", Port: -1, JetStream: true, StoreDir: storage, NoLog: true, NoSigs: true,
			SyncAlways: syncEvery == 0, SyncInterval: syncEvery,
		})
		if err != nil {
			return nil, err
		}
		go s.embedded.Start()
		if !s.embedded.ReadyForConnections(10 * time.Second) {
			return nil, errors.New("embedded NATS did not become ready")
		}
		brokerURL = s.embedded.ClientURL()
	}
	for _, raw := range strings.Split(brokerURL, ",") {
		u, e := url.Parse(strings.TrimSpace(raw))
		if e != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Hostname() == "" || (u.Scheme != "nats" && u.Scheme != "tls") {
			return nil, errors.New("NATS URL must be nats:// or tls:// without embedded credentials")
		}
		if (a.CAFile != "" || a.TokenFile != "" || a.CredentialsFile != "") && u.Scheme != "tls" {
			return nil, errors.New("NATS credentials and custom CA require tls://")
		}
	}
	opts := []nc.Option{nc.Timeout(5 * time.Second), nc.MaxReconnects(-1)}
	if a.TokenFile != "" {
		token, e := security.ReadToken(a.TokenFile)
		if e != nil {
			return nil, e
		}
		opts = append(opts, nc.Token(token))
	}
	if a.CredentialsFile != "" {
		opts = append(opts, nc.UserCredentials(a.CredentialsFile))
	}
	if a.CAFile != "" {
		opts = append(opts, nc.RootCAs(a.CAFile))
	}
	s.Conn, err = nc.Connect(brokerURL, opts...)
	if err != nil {
		return nil, errors.New("cannot connect to configured NATS broker")
	}
	s.JS, err = s.Conn.JetStream(nc.MaxWait(5 * time.Second))
	if err != nil {
		return nil, err
	}
	s.WorkStream = namespace + "_MAILBOXES"
	s.EventStream = namespace + "_EVENTS"
	s.PoolStream = namespace + "_POOLS"
	s.PoolPrefix = namespace + ".pool."
	s.WorkPrefix = namespace + ".mailbox."
	s.EventSubject = namespace + ".events"
	for _, cfg := range []*nc.StreamConfig{
		{Name: s.WorkStream, Subjects: []string{s.WorkPrefix + ">"}, Retention: nc.WorkQueuePolicy, Storage: nc.FileStorage, Replicas: replicas, MaxBytes: 64 << 20, MaxMsgs: 10000, MaxMsgSize: 1024, Discard: nc.DiscardNew, Duplicates: 2 * time.Minute},
		{Name: s.PoolStream, Subjects: []string{s.PoolPrefix + ">"}, Retention: nc.WorkQueuePolicy, Storage: nc.FileStorage, Replicas: replicas, MaxBytes: 64 << 20, MaxMsgs: 10000, MaxMsgSize: 1024, Discard: nc.DiscardNew, Duplicates: 2 * time.Minute},
		{Name: s.EventStream, Subjects: []string{s.EventSubject}, Retention: nc.LimitsPolicy, Storage: nc.FileStorage, Replicas: replicas, MaxMsgs: 10000, MaxBytes: 16 << 20, MaxAge: 7 * 24 * time.Hour, Discard: nc.DiscardOld},
	} {
		info, e := s.JS.StreamInfo(cfg.Name)
		if errors.Is(e, nc.ErrStreamNotFound) {
			_, e = s.JS.AddStream(cfg)
		} else if e == nil && cfg.Name == s.WorkStream && len(info.Config.Subjects) == 1 && info.Config.Subjects[0] == strings.TrimSuffix(s.WorkPrefix, ".") &&
			info.Config.Storage == nc.FileStorage && info.Config.Replicas == replicas && info.Config.Retention == nc.WorkQueuePolicy {
			// The old layout cannot be safely re-routed with outstanding work.
			// Upgrade an empty stream only; preserve registry/state/receipts.
			if info.State.Msgs != 0 {
				return nil, fmt.Errorf("legacy mailbox stream %s contains work; drain/reconcile using the previous version before upgrading", cfg.Name)
			}
			e = s.JS.DeleteConsumer(cfg.Name, "delivery")
			if errors.Is(e, nc.ErrConsumerNotFound) {
				e = nil
			}
			if e == nil {
				info.Config.Subjects = cfg.Subjects
				_, e = s.JS.UpdateStream(&info.Config)
			}
		} else if e == nil && (info.Config.Storage != nc.FileStorage || info.Config.Replicas != replicas || info.Config.Retention != cfg.Retention || len(info.Config.Subjects) != 1 || info.Config.Subjects[0] != cfg.Subjects[0]) {
			e = fmt.Errorf("existing stream %s incompatible with configuration", cfg.Name)
		}
		if e != nil {
			return nil, e
		}
	}
	for _, b := range []struct {
		name string
		dest *nc.KeyValue
	}{
		{namespace + "_REGISTRY", &s.Registry}, {namespace + "_DELIVERIES", &s.Deliveries}, {namespace + "_COLLECTIONS", &s.Collections},
	} {
		*b.dest, err = s.JS.KeyValue(b.name)
		if errors.Is(err, nc.ErrBucketNotFound) {
			*b.dest, err = s.JS.CreateKeyValue(&nc.KeyValueConfig{Bucket: b.name, Storage: nc.FileStorage, Replicas: replicas, History: 1, MaxBytes: 128 << 20, MaxValueSize: 512 << 10})
		}
		if err != nil {
			return nil, err
		}
	}
	// Dedicated bounded application-state bucket. Native KV provides CAS and watch.
	bucket := namespace + "_AGENT_STATE"
	s.State, err = s.JS.KeyValue(bucket)
	if errors.Is(err, nc.ErrBucketNotFound) {
		s.State, err = s.JS.CreateKeyValue(&nc.KeyValueConfig{Bucket: bucket, Storage: nc.FileStorage, Replicas: replicas, History: 1, MaxBytes: 32 << 20, MaxValueSize: 17 << 10})
	}
	if err != nil {
		return nil, err
	}
	infoState, err := s.JS.StreamInfo("KV_" + bucket)
	if err != nil {
		return nil, err
	}
	if infoState.Config.Storage != nc.FileStorage || infoState.Config.Replicas != replicas || infoState.Config.MaxBytes != 32<<20 || infoState.Config.MaxMsgSize != 17<<10 || infoState.Config.MaxAge != 0 || infoState.Config.MaxMsgsPerSubject != 1 || infoState.Config.Discard != nc.DiscardNew {
		return nil, fmt.Errorf("incompatible application state bucket %s", bucket)
	}
	return s, nil
}

func (s *Store) Close() {
	if s.Conn != nil {
		// NAK and progress acknowledgments are asynchronous. Flush before
		// closing the connection or stopping an embedded server.
		_ = s.Conn.FlushTimeout(5 * time.Second)
		s.Conn.Close()
	}
	if s.embedded != nil {
		s.embedded.Shutdown()
		s.embedded.WaitForShutdown()
	}
}

// MailboxConsumer binds a single durable pull consumer to a logical recipient.
// MaxAckPending=1 retains the backlog while the current item is in flight,
// delayed, or awaiting status observation.
func (s *Store) MailboxConsumer(id string) (*nc.Subscription, error) {
	return s.consumer(s.WorkStream, s.WorkPrefix+id, "mailbox_"+id, 1)
}

// PoolConsumer binds a durable pull consumer to an interchangeable worker pool.
func (s *Store) PoolConsumer(id string) (*nc.Subscription, error) {
	return s.consumer(s.PoolStream, s.PoolPrefix+id, "pool_"+id, poolAckPending)
}

func (s *Store) consumer(stream, subject, durable string, maxPending int) (*nc.Subscription, error) {
	cfg := &nc.ConsumerConfig{Durable: durable, AckPolicy: nc.AckExplicitPolicy, AckWait: 10 * time.Second, MaxAckPending: maxPending, FilterSubject: subject}
	info, err := s.JS.ConsumerInfo(stream, durable)
	if errors.Is(err, nc.ErrConsumerNotFound) {
		_, err = s.JS.AddConsumer(stream, cfg)
	} else if err == nil && (info.Config.FilterSubject != subject || info.Config.AckPolicy != nc.AckExplicitPolicy || info.Config.MaxAckPending != maxPending || info.Config.AckWait != cfg.AckWait) {
		return nil, fmt.Errorf("incompatible consumer %s", durable)
	}
	if err != nil {
		return nil, err
	}
	return s.JS.PullSubscribe(subject, durable, nc.Bind(stream, durable))
}
