package main

// Rates are percentages. Minimum is a per-order floor in CNY, not a fixed surcharge.
type platformFee struct {
	Rate    string `json:"rate"`
	Minimum string `json:"minimum"`
}

var feeDefaults = map[string]map[string]platformFee{
	cloudShopBase: {"1": {"6", "0.10"}, "4": {"6", "0.10"}, "5": {"6", "0.10"}},
	catFKBase:     {"1": {"1.8", "0.00"}, "4": {"2.8", "0.00"}, "5": {"2.8", "0.00"}},
}

// Never trust a stale client to price a new channel. Preserve a pre-existing
// custom pair only when explicitly resubmitted for the same store and channel.
func (s *Shop) usePlatformFee(previous *Shop) {
	fee, ok := feeDefaults[s.Base][s.Channel]
	if !ok {
		return
	}
	if previous != nil && previous.Base == s.Base && previous.Channel == s.Channel &&
		s.Rate == previous.Rate && s.Minimum == previous.Minimum && s.Rate != "" && s.Minimum != "" {
		return
	}
	s.Rate, s.Minimum = fee.Rate, fee.Minimum
}
