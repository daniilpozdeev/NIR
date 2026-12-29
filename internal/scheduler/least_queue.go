package scheduler

import "nir/internal/model"

func chooseLeastQueue(states []model.WorkerState) int {
	best := -1
	for index, worker := range states {
		if !worker.Available {
			continue
		}
		if best < 0 || worker.PendingJobs < states[best].PendingJobs ||
			(worker.PendingJobs == states[best].PendingJobs && worker.ID < states[best].ID) {
			best = index
		}
	}
	return best
}
