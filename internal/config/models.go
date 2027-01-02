package config

import "nexus/internal/resilience"

type Snapshot struct {
	Revision int64
	Plans    []Plan
	Routes   []Route
}
type Plan struct {
	ID       int64
	Name     string
	Capacity int
	Refill   float64
}
type Route struct {
	ID                                                int64
	Policy                                            resilience.Policy
	Name, Method, Path, Prefix, Permission, Algorithm string
	Backends                                          []Backend
}
type Backend struct {
	URL    string
	Weight int
}
