package main

import "slices"

// Rates are percentages. Minimum is a per-order floor in CNY, not a fixed surcharge.
type platformFee struct {
	Rate    string `json:"rate"`
	Minimum string `json:"minimum"`
}

var feeDefaults = map[string]map[string]platformFee{
	cloudShopBase: {"1": {"6", "0.10"}, "4": {"6", "0.10"}, "5": {"6", "0.10"}},
	catFKBase:     {"1": {"1.8", "0.00"}, "4": {"2.8", "0.00"}, "5": {"2.8", "0.00"}},
}

func (s Shop) channelFee(id string) platformFee {
	if s.Channels == nil && s.Channel == id {
		return platformFee{s.Rate, s.Minimum}
	}
	return s.Fees[id]
}

// Never trust a stale client to price a new channel. Preserve a pre-existing
// custom pair only when explicitly resubmitted for the same store and channel.
func (s *Shop) usePlatformFee(previous *Shop) {
	ids := s.channelIDs()
	if len(ids) == 0 {
		return
	}
	fees := make(map[string]platformFee, len(ids))
	for _, id := range ids {
		submitted := s.channelFee(id)
		fee, ok := feeDefaults[s.Base][id]
		retain := previous != nil && previous.Base == s.Base && slices.Contains(previous.channelIDs(), id) &&
			submitted.Rate != "" && submitted.Minimum != "" && submitted == previous.channelFee(id)
		if !ok || retain {
			fee = submitted
		}
		fees[id] = fee
	}
	if s.Channels != nil {
		s.Fees = fees
	}
	s.Channel = ids[0]
	s.Rate, s.Minimum = fees[s.Channel].Rate, fees[s.Channel].Minimum
}

func (s Shop) validFees() bool {
	for _, id := range s.Channels {
		fee := s.Fees[id]
		if rate, minimum := fen(fee.Rate), fen(fee.Minimum); rate < 0 || rate > 10000 || minimum < 0 || minimum > 10000 {
			return false
		}
	}
	return len(s.Channels) > 0
}
