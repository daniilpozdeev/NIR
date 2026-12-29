package scheduler

import "nir/internal/model"

// chooseRoundRobin expects workers in ascending ID order.
func chooseRoundRobin(states []model.WorkerState, next *int) int {
	if len(states) == 0 {
		return -1
	}
	for offset := 0; offset < len(states); offset++ {
		index := (*next + offset) % len(states)
		if states[index].Available {
			*next = (index + 1) % len(states)
			return index
		}
	}
	return -1
}
