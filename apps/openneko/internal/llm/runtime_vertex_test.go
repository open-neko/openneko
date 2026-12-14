package llm

import "testing"

func TestGeminiOnVertexWithAnAPIKey(t *testing.T) {
	s := Settings{Provider: "google-gemini", Model: "gemini-3.8-flash", Config: map[string]any{"projectId": "my-project"}}
	route, err := AxRoute(s)
	if err != nil {
		t.Fatal(err)
	}
	want := "https://aiplatform.googleapis.com/v1/projects/my-project/locations/global/publishers/google"
	if route.Provider != "google-gemini" || route.URL != want {
		t.Fatalf("route = %+v", route)
	}
	door, err := DoorRouteFor(AxModelRoute{Provider: route.Provider, Model: route.Model, URL: route.URL}, "key")
	if err != nil {
		t.Fatal(err)
	}
	if door.Upstream != want || door.Header != "x-goog-api-key" || door.API != DoorGemini {
		t.Fatalf("door = %+v", door)
	}

	s.Config["region"] = "europe-west4"
	route, err = AxRoute(s)
	want = "https://europe-west4-aiplatform.googleapis.com/v1/projects/my-project/locations/europe-west4/publishers/google"
	if err != nil || route.URL != want {
		t.Fatalf("route = %+v, %v", route, err)
	}

	s.Config["region"] = "bad/region"
	if _, err := AxRoute(s); err == nil {
		t.Fatal("a bad region passed")
	}

	plain, err := AxRoute(Settings{Provider: "google-gemini", Model: "gemini-3.8-flash", Config: map[string]any{"region": "global"}})
	if err != nil || plain.URL != "" {
		t.Fatalf("with no project the route = %+v, %v", plain, err)
	}
}
