package app

import "time"

// 原生公开读只接受明确同意的单个网址；确认时重新取材，不沿用模型授权。
type NativePublicSourceRequest struct {
	URL             string `json:"url"`
	Match           string `json:"match"`
	Kind            string `json:"kind"`
	AllowPublicRead bool   `json:"allow_public_read"`
}
type NativePublicSourceConfirmRequest struct {
	NativePublicSourceRequest
	BaseDigest   string `json:"base_digest"`
	SourceDigest string `json:"source_digest"`
	ReviewDigest string `json:"review_digest"`
}
type NativePublicSourcePreview struct {
	URL          string     `json:"url"`
	Match        string     `json:"match"`
	Kind         string     `json:"kind"`
	BaseDigest   string     `json:"base_digest"`
	SourceDigest string     `json:"source_digest"`
	ObservedAt   time.Time  `json:"observed_at"`
	Excerpt      string     `json:"excerpt"`
	Status       string     `json:"status"`
	ReviewDigest string     `json:"review_digest,omitempty"`
	RecordID     string     `json:"record_id,omitempty"`
	ExpiresAt    *time.Time `json:"expires_at,omitempty"`
}
type NativePublicSourceReceipt struct {
	RecordID     string    `json:"record_id"`
	Kind         string    `json:"kind"`
	URL          string    `json:"url"`
	BaseDigest   string    `json:"base_digest"`
	NewDigest    string    `json:"new_digest"`
	SourceDigest string    `json:"source_digest"`
	ReviewDigest string    `json:"review_digest"`
	ObservedAt   time.Time `json:"observed_at"`
	ExpiresAt    time.Time `json:"expires_at"`
	State        string    `json:"state"`
}

// 跟踪一条明确的原记录；输入不能替换网址或指定工作区。
type NativeSignalTrackRequest struct {
	BaseDigest    string `json:"base_digest"`
	RecordID      string `json:"record_id"`
	Title         string `json:"title"`
	Match         string `json:"match"`
	EveryMinutes  int    `json:"every_minutes"`
	DurationHours int    `json:"duration_hours"`
	Checks        int    `json:"checks"`
}
type NativeSignalTrackConfirmRequest struct {
	NativeSignalTrackRequest
	MandateID    string    `json:"mandate_id"`
	CreatedAt    time.Time `json:"created_at"`
	Until        time.Time `json:"until"`
	ValidUntil   time.Time `json:"valid_until"`
	ReviewDigest string    `json:"review_digest"`
}
type NativeSignalTrackPreview struct {
	Status        string                 `json:"status"`
	BaseDigest    string                 `json:"base_digest"`
	RecordID      string                 `json:"record_id,omitempty"`
	Title         string                 `json:"title,omitempty"`
	URL           string                 `json:"url,omitempty"`
	Match         string                 `json:"match,omitempty"`
	EveryMinutes  int                    `json:"every_minutes,omitempty"`
	DurationHours int                    `json:"duration_hours,omitempty"`
	Checks        int                    `json:"checks,omitempty"`
	MandateID     string                 `json:"mandate_id,omitempty"`
	CreatedAt     *time.Time             `json:"created_at,omitempty"`
	Until         *time.Time             `json:"until,omitempty"`
	ValidUntil    *time.Time             `json:"valid_until,omitempty"`
	ReviewDigest  string                 `json:"review_digest,omitempty"`
	Existing      *NativeSignalTrackView `json:"existing,omitempty"`
}
type NativeSignalTrackView struct {
	MandateID       string     `json:"mandate_id"`
	Status          string     `json:"status"`
	State           string     `json:"state,omitempty"`
	Phase           string     `json:"phase,omitempty"`
	Revision        uint64     `json:"revision,omitempty"`
	Title           string     `json:"title,omitempty"`
	RecordID        string     `json:"record_id,omitempty"`
	IntervalNS      int64      `json:"interval_ns,omitempty"`
	Checks          int        `json:"checks,omitempty"`
	ChecksPerformed *int       `json:"checks_performed,omitempty"`
	CreatedAt       *time.Time `json:"created_at,omitempty"`
	Until           *time.Time `json:"until,omitempty"`
	NextAt          *time.Time `json:"next_at,omitempty"`

	SourceURL   string                      `json:"source_url,omitempty"`
	Match       string                      `json:"match,omitempty"`
	TickAllowed *bool                       `json:"tick_allowed,omitempty"`
	LastCheck   *NativeSignalTrackLastCheck `json:"last_check,omitempty"`
}

// NativeSignalTrackLastCheck 只回显已持久化的最后检查，无网页正文。
type NativeSignalTrackLastCheck struct {
	At     time.Time `json:"at"`
	Result string    `json:"result"`
	Digest string    `json:"digest"`
}

type NativeSignalTrackCheckRequest struct {
	MandateID       string `json:"mandate_id"`
	Revision        uint64 `json:"revision"`
	AllowPublicRead bool   `json:"allow_public_read"`
}

type NativeSignalTrackControlRequest struct {
	MandateID string `json:"mandate_id"`
	Revision  uint64 `json:"revision"`
	Action    string `json:"action"`
}

type NativeSignalTrackActionReceipt struct {
	MandateID    string                 `json:"mandate_id"`
	Action       string                 `json:"action"`
	BaseRevision uint64                 `json:"base_revision"`
	NewRevision  uint64                 `json:"new_revision,omitempty"`
	Status       string                 `json:"status"`
	View         *NativeSignalTrackView `json:"view,omitempty"`
}
