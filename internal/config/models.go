package config

type Snapshot struct {
	Plans  []Plan
	Routes []Route
}
type Plan struct {
	ID       int64
	Name     string
	Capacity int
	Refill   float64
}
type Route struct {
	Name, Method, Path, Prefix, Permission, Algorithm string
	Backends                                          []Backend
}
type Backend struct {
	URL    string
	Weight int
}
