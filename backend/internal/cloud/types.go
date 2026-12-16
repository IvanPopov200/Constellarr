// Package cloud connects an explicitly enrolled installation to hosted services.
package cloud

import "time"

const Policy = 1

type Settings struct {
	Enabled     bool `json:"enabled"`
	Policy      int  `json:"policy"`
	Diagnostics bool `json:"diagnostics"`
	Analytics   bool `json:"analytics"`
	AI          bool `json:"ai"`
}

type Status struct {
	Settings
	Available         bool        `json:"available"`
	Endpoint          string      `json:"endpoint"`
	Decided           bool        `json:"decided"`
	Legacy            bool        `json:"legacy"`
	AIAvailable       bool        `json:"aiAvailable"`
	AcceptedAt        *time.Time  `json:"acceptedAt,omitempty"`
	PendingSync       bool        `json:"pendingSync"`
	PreviousEndpoints []string    `json:"previousEndpoints,omitempty"`
	PendingRemoval    bool        `json:"pendingRemoval"`
	LastReportAt      *time.Time  `json:"lastReportAt,omitempty"`
	Report            *Report     `json:"report,omitempty"`
	Diagnoses         []Diagnosis `json:"diagnoses,omitempty"`
}

type Preference struct {
	Enabled bool `json:"enabled"`
}

type Personalization struct {
	Available bool `json:"available"`
	Enabled   bool `json:"enabled"`
}

type Report struct {
	Version  string    `json:"version"`
	Errors   []Failure `json:"errors,omitempty"`
	Platform *Platform `json:"platform,omitempty"`
}

type Platform struct {
	OS        string `json:"os"`
	Arch      string `json:"arch"`
	Completed int    `json:"completed"`
	Failed    int    `json:"failed"`
}

type Failure struct {
	Code  string `json:"code"`
	Count int    `json:"count"`
}

type Diagnosis struct {
	Code   string `json:"code"`
	Advice string `json:"advice"`
}
