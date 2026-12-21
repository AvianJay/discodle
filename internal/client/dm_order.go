package client

import (
	"sort"
	"strconv"
)

// Discord snowflakes can differ by a single bit above the exact range of
// float64. An empty conversation has no last message: use its creation ID.
func dmSnowflake(id string) uint64 {
	if len(id) > 20 {
		return 0
	}
	n, err := strconv.ParseUint(id, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func dmActivity(row *Item) uint64 {
	if id := dmSnowflake(row.LastMessageID); id != 0 {
		return id
	}
	return dmSnowflake(row.ID)
}

func dmBefore(a, b *Item) bool {
	// Preserve access to requests and spam without letting either displace
	// active conversations from the first pages.
	if a.Spam != b.Spam {
		return !a.Spam
	}
	if !a.Spam && a.MessageRequest != b.MessageRequest {
		return !a.MessageRequest
	}
	return dmActivity(a) > dmActivity(b)
}

// SortDMs orders one-to-one and group DMs together, newest activity first.
// Preserve the previous order on equal keys to avoid unnecessary E-Ink updates.
func SortDMs(items []Item) {
	sort.SliceStable(items, func(i, j int) bool {
		return dmBefore(&items[i], &items[j])
	})
}

// BumpDM promotes a known conversation in a sorted inbox without sorting the
// entire directory on every message. A delayed event cannot rewind activity.
func BumpDM(items []Item, channelID, messageID string) bool {
	message := dmSnowflake(messageID)
	if message == 0 || !valid(channelID) {
		return false
	}
	for i := range items {
		if items[i].ID != channelID {
			continue
		}
		if message <= dmActivity(&items[i]) {
			return false
		}
		row := items[i]
		row.LastMessageID = messageID
		j := i
		for j > 0 && dmBefore(&row, &items[j-1]) {
			j--
		}
		copy(items[j+1:i+1], items[j:i])
		items[j] = row
		return true
	}
	return false
}
