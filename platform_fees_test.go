package main

import (
	"github.com/stretchr/testify/require"
	"testing"
)

func TestSharedFeeRules(t *testing.T) {
	for _, tc := range []struct {
		base, id string
		one, ten int64
	}{
		{cloudShopBase, "1", 110, 1060}, {cloudShopBase, "4", 110, 1060}, {cloudShopBase, "5", 110, 1060},
		{catFKBase, "1", 102, 1018}, {catFKBase, "4", 103, 1028}, {catFKBase, "5", 103, 1028},
	} {
		s := Shop{Base: tc.base, Channel: tc.id, Rate: "0", Minimum: "0"}
		s.usePlatformFee(nil)
		require.Equal(t, tc.one, s.ceiling(100))
		require.Equal(t, tc.ten, s.ceiling(1000))
	}
	old := Shop{Base: catFKBase, Channel: "1", Rate: "2.5", Minimum: "0.05"}
	edited := old
	edited.Name = "renamed"
	edited.usePlatformFee(&old)
	require.Equal(t, old.Rate, edited.Rate)
	require.Equal(t, old.Minimum, edited.Minimum)
	edited.Channel = "4"
	edited.usePlatformFee(&old)
	require.Equal(t, "2.8", edited.Rate)
	require.Equal(t, "0.00", edited.Minimum)
	edited.Channel = "1"
	edited.Rate = ""
	edited.Minimum = ""
	edited.usePlatformFee(&old)
	require.Equal(t, "1.8", edited.Rate)
}
