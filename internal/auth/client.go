package auth

type Client struct {
	PlanID      int64
	ID          string
	Name        string
	Plan        string
	Active      bool
	Capacity    int
	RefillRate  float64
	Permissions []string
}

func (c Client) HasPermission(permission string) bool {

	for _, p := range c.Permissions {

		if p == permission {
			return true
		}
	}

	return false
}
