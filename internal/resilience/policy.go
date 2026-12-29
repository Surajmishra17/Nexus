package resilience

type Policy struct {
	MaxRetries            int
	RetryBaseDelayMS      int
	RetryMaxDelayMS       int
	AttemptTimeoutMS      int
	TotalTimeoutMS        int
	FailureThreshold      int
	SuccessThreshold      int
	OpenTimeoutMS         int
	MaxConcurrentRequests int
}

func Default() Policy {
	return Policy{
		MaxRetries:            2,
		RetryBaseDelayMS:      100,
		RetryMaxDelayMS:       1000,
		AttemptTimeoutMS:      2000,
		TotalTimeoutMS:        6000,
		FailureThreshold:      5,
		SuccessThreshold:      2,
		OpenTimeoutMS:         15000,
		MaxConcurrentRequests: 100,
	}
}

func (p Policy) Valid() bool {
	return p.MaxRetries >= 0 && p.MaxRetries <= 5 &&
		p.RetryBaseDelayMS >= 1 && p.RetryBaseDelayMS <= 10000 &&
		p.RetryMaxDelayMS >= 1 && p.RetryMaxDelayMS <= 30000 &&
		p.AttemptTimeoutMS >= 1 && p.AttemptTimeoutMS <= 120000 &&
		p.TotalTimeoutMS >= 1 && p.TotalTimeoutMS <= 300000 &&
		p.FailureThreshold >= 1 && p.FailureThreshold <= 1000 &&
		p.SuccessThreshold >= 1 && p.SuccessThreshold <= 100 &&
		p.OpenTimeoutMS >= 100 && p.OpenTimeoutMS <= 600000 &&
		p.MaxConcurrentRequests >= 1 && p.MaxConcurrentRequests <= 10000 &&
		p.RetryBaseDelayMS <= p.RetryMaxDelayMS && p.AttemptTimeoutMS <= p.TotalTimeoutMS
}
