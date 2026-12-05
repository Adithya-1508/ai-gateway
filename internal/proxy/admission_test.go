package proxy

import "testing"

func TestAdmissionControllerCapacity(t *testing.T) {
	controller, err := NewAdmissionController(2)
	if err != nil {
		t.Fatal(err)
	}

	if !controller.TryAcquire() {
		t.Fatal("first request should be admitted")
	}

	if !controller.TryAcquire() {
		t.Fatal("second request should be admitted")
	}

	if controller.TryAcquire() {
		t.Fatal("third request should be rejected")
	}

	controller.Release()

	if !controller.TryAcquire() {
		t.Fatal("released capacity should be reusable")
	}

	controller.Release()
	controller.Release()
}

func TestAdmissionControllerInvalidCapacity(t *testing.T) {
	for _, capacity := range []int{0, -1, -10} {
		controller, err := NewAdmissionController(capacity)

		if err == nil || controller != nil {
			t.Errorf("expected invalid capacity error for %d", capacity)
		}
	}
}

func TestHandlerConfiguredCapacity(t *testing.T) {
	upstream := NewUpstreamClient("http://127.0.0.1:11434")

	handler, err := NewHandlerWithCapacity(
		upstream,
		1,
	)
	if err != nil {
		t.Fatal(err)
	}

	if !handler.admission.TryAcquire() {
		t.Fatal("first slot should be available")
	}
	defer handler.admission.Release()

	if handler.admission.TryAcquire() {
		handler.admission.Release()
		t.Fatal("configured capacity exceeded")
	}
}

func TestHandlerInvalidCapacity(t *testing.T) {
	upstream := NewUpstreamClient("http://127.0.0.1:11434")

	handler, err := NewHandlerWithCapacity(upstream, 0)

	if err == nil || handler != nil {
		t.Fatal("expected invalid capacity error")
	}
}
