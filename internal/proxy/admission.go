package proxy

import "errors"

type AdmissionController struct {
	slots chan struct{}
}

func NewAdmissionController(maxConcurrent int) (*AdmissionController, error) {
	if maxConcurrent <= 0 {
		return nil, errors.New("max concurrent requests must be positive")
	}

	return &AdmissionController{slots: make(chan struct{}, maxConcurrent)}, nil
}

func (a *AdmissionController) TryAcquire() bool {
	select {
	case a.slots <- struct{}{}:
		return true
	default:
		return false
	}
}

func (a *AdmissionController) Release() {
	<-a.slots
}
