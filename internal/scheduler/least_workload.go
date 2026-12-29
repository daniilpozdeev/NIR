package scheduler

import "nir/internal/model"

func chooseLeastWorkload(states []model.WorkerState) int {
	best := -1
	for index, worker := range states {
		if !worker.Available {
			continue
		}
		if best < 0 || worker.PendingAudioSeconds < states[best].PendingAudioSeconds ||
			(worker.PendingAudioSeconds == states[best].PendingAudioSeconds && worker.ID < states[best].ID) {
			best = index
		}
	}
	return best
}
