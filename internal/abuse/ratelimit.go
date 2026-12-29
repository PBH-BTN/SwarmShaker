package abuse

import (
	"golang.org/x/time/rate"
)

func PerMinute(n int) *rate.Limiter { return rate.NewLimiter(rate.Limit(n)/60, n) }
