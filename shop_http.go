package main

import (
	"bytes"
	"encoding/json"
	"errors"
)

// shopRequest keeps HTTP input semantics separate from database decoding. A
// missing channels field retains the legacy single-channel behavior. An
// explicit null is invalid because it would otherwise be indistinguishable
// from that legacy form after JSON unmarshalling.
type shopRequest struct {
	Shop
	ClearToken bool `json:"clear_token"`
}

func (s *shopRequest) UnmarshalJSON(data []byte) error {
	var input struct {
		Shop
		ClearToken bool            `json:"clear_token"`
		Channels   json.RawMessage `json:"channels"`
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return err
	}
	if input.Channels != nil && bytes.Equal(bytes.TrimSpace(input.Channels), []byte("null")) {
		return errors.New("channels must be omitted or an array")
	}
	if input.Channels != nil {
		if err := json.Unmarshal(input.Channels, &input.Shop.Channels); err != nil {
			return err
		}
	}
	s.Shop = input.Shop
	s.ClearToken = input.ClearToken
	return nil
}
