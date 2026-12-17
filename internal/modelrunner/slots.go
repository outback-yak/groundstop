package modelrunner

import (
	"context"
	"strings"
)

// FreeSlot finds where a short call the host makes itself can go without
// displacing a conversation another sandbox has cached on the server (SPEC
// 8.1).
//
// llama.cpp's llama-server keeps each conversation in a slot, says how many
// it has in /props and what each holds in /slots, and gives a new
// conversation a slot that holds nothing before it takes one that holds a
// conversation. The call takes the last slot that holds nothing, and only
// while another one also holds nothing, which the next conversation then
// takes. FreeSlot returns that slot's number for the request's id_slot.
//
// A server that has no slots (Splash, and servers that cache by prompt
// rather than by conversation) gives -1 and true: a short call there costs a
// few pages of cache and displaces nothing. ok is false, with the reason,
// when there is no slot to use.
func FreeSlot(ctx context.Context, baseURL string) (slot int, ok bool, why string) {
	base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(baseURL, "/"), "/v1"), "/")
	var props struct {
		TotalSlots int `json:"total_slots"`
	}
	if !getJSON(ctx, base+"/props", &props) || props.TotalSlots == 0 {
		return -1, true, ""
	}
	var slots []struct {
		ID         int  `json:"id"`
		Processing bool `json:"is_processing"`
		Cached     int  `json:"n_prompt_tokens"`
	}
	if !getJSON(ctx, base+"/slots", &slots) {
		return 0, false, "the model server does not list its slots"
	}
	empty := []int{}
	for _, s := range slots {
		if !s.Processing && s.Cached == 0 {
			empty = append(empty, s.ID)
		}
	}
	if len(empty) < 2 {
		return 0, false, "fewer than two slots of the model server hold nothing"
	}
	return empty[len(empty)-1], true, ""
}
