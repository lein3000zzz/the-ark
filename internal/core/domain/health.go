// Package domain holds the types the application is about, free of any transport or storage.
package domain

import "time"

// HealthStatus is how the application as a whole is doing.
type HealthStatus string

// How the application can be doing.
const (
	HealthOK       HealthStatus = "ok"
	HealthDegraded HealthStatus = "degraded"
)

// ComponentStatus is how one dependency is doing.
type ComponentStatus string

// How a dependency can be doing.
const (
	ComponentUp   ComponentStatus = "up"
	ComponentDown ComponentStatus = "down"
)

// ComponentHealth is one dependency as last checked.
type ComponentHealth struct {
	Status  ComponentStatus
	Latency time.Duration
}

// Health is the application and what it depends on, at one moment.
type Health struct {
	Status    HealthStatus
	Database  ComponentHealth
	CheckedAt time.Time
}
