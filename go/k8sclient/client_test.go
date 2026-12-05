package k8sclient

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/rest"

	"go.f110.dev/kubeproto/go/apis/appsv1"
	"go.f110.dev/kubeproto/go/apis/corev1"
	"go.f110.dev/kubeproto/go/apis/metav1"
	"go.f110.dev/kubeproto/go/internal/assertion"
)

func TestApply(t *testing.T) {
	var req *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req = r
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"test","namespace":"default"}}`))
	}))
	t.Cleanup(srv.Close)
	s, err := NewSet(&rest.Config{Host: srv.URL})
	assertion.MustNoError(t, err)

	d, err := s.AppsV1.ApplyDeployment(
		t.Context(),
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: metav1.NamespaceDefault}},
		metav1.ApplyOptions{FieldManager: "test", Force: true},
	)
	assertion.MustNoError(t, err)
	assertion.Equal(t, "test", d.Name)

	assertion.Equal(t, http.MethodPatch, req.Method)
	assertion.Equal(t, "/apis/apps/v1/namespaces/default/deployments/test", req.URL.Path)
	assertion.Equal(t, "test", req.URL.Query().Get("fieldManager"))
	assertion.Equal(t, "true", req.URL.Query().Get("force"))
	assertion.Equal(t, "application/apply-patch+yaml", req.Header.Get("Content-Type"))
	var applied map[string]any
	assertion.MustNoError(t, json.Unmarshal(body, &applied))
	assertion.Equal(t, "apps/v1", applied["apiVersion"])
	assertion.Equal(t, "Deployment", applied["kind"])
}

func TestApplyStatus(t *testing.T) {
	var req *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req = r
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"test","namespace":"default"},"status":{"replicas":1}}`))
	}))
	t.Cleanup(srv.Close)
	s, err := NewSet(&rest.Config{Host: srv.URL})
	assertion.MustNoError(t, err)

	d, err := s.AppsV1.ApplyStatusDeployment(
		t.Context(),
		&appsv1.Deployment{
			ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: metav1.NamespaceDefault, Labels: map[string]string{"app": "test"}},
			Spec:       &appsv1.DeploymentSpec{Replicas: 3},
			Status:     &appsv1.DeploymentStatus{Replicas: 1},
		},
		metav1.ApplyOptions{FieldManager: "test", Force: true},
	)
	assertion.MustNoError(t, err)
	assertion.Equal(t, 1, d.Status.Replicas)

	assertion.Equal(t, http.MethodPatch, req.Method)
	assertion.Equal(t, "/apis/apps/v1/namespaces/default/deployments/test/status", req.URL.Path)
	assertion.Equal(t, "test", req.URL.Query().Get("fieldManager"))
	assertion.Equal(t, "true", req.URL.Query().Get("force"))
	assertion.Equal(t, "application/apply-patch+yaml", req.Header.Get("Content-Type"))
	var applied map[string]any
	assertion.MustNoError(t, json.Unmarshal(body, &applied))
	assertion.Len(t, applied, 4)
	assertion.Equal(t, "apps/v1", applied["apiVersion"])
	assertion.Equal(t, "Deployment", applied["kind"])
	appliedMeta := applied["metadata"].(map[string]any)
	assertion.Len(t, appliedMeta, 2)
	assertion.Equal(t, "test", appliedMeta["name"])
	assertion.Equal(t, "default", appliedMeta["namespace"])
	assertion.Equal[any](t, float64(1), applied["status"].(map[string]any)["replicas"])
}

func TestPatch(t *testing.T) {
	var req *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req = r
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"test","namespace":"default","finalizers":["test"]}}`))
	}))
	t.Cleanup(srv.Close)
	s, err := NewSet(&rest.Config{Host: srv.URL})
	assertion.MustNoError(t, err)

	patch := []byte(`{"metadata":{"finalizers":["test"]}}`)
	d, err := s.AppsV1.PatchDeployment(t.Context(), metav1.NamespaceDefault, "test", types.MergePatchType, patch, metav1.PatchOptions{FieldManager: "test"})
	assertion.MustNoError(t, err)
	assertion.Len(t, d.Finalizers, 1)
	assertion.Equal(t, "test", d.Finalizers[0])

	assertion.Equal(t, http.MethodPatch, req.Method)
	assertion.Equal(t, "/apis/apps/v1/namespaces/default/deployments/test", req.URL.Path)
	assertion.Equal(t, "test", req.URL.Query().Get("fieldManager"))
	assertion.Equal(t, false, req.URL.Query().Has("force"))
	assertion.Equal(t, "application/merge-patch+json", req.Header.Get("Content-Type"))
	assertion.Equal(t, string(patch), string(body))
}

func TestPatchClusterScopedSubresource(t *testing.T) {
	var req *http.Request
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		req = r
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"apiVersion":"v1","kind":"Namespace","metadata":{"name":"test"},"status":{"phase":"Active"}}`))
	}))
	t.Cleanup(srv.Close)
	s, err := NewSet(&rest.Config{Host: srv.URL})
	assertion.MustNoError(t, err)

	patch := []byte(`[{"op":"replace","path":"/status/phase","value":"Active"}]`)
	ns, err := s.CoreV1.PatchNamespace(t.Context(), "test", types.JSONPatchType, patch, metav1.PatchOptions{}, "status")
	assertion.MustNoError(t, err)
	assertion.Equal(t, "test", ns.Name)

	assertion.Equal(t, http.MethodPatch, req.Method)
	assertion.Equal(t, "/api/v1/namespaces/test/status", req.URL.Path)
	assertion.Equal(t, "application/json-patch+json", req.Header.Get("Content-Type"))
	assertion.Equal(t, string(patch), string(body))
}

func TestTrace(t *testing.T) {
	sr := tracetest.NewSpanRecorder()
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSpanProcessor(sr)))
	t.Cleanup(func() { otel.SetTracerProvider(noop.NewTracerProvider()) })

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.Method == http.MethodGet {
			w.WriteHeader(http.StatusNotFound)
			w.Write([]byte(`{"apiVersion":"v1","kind":"Status","status":"Failure","reason":"NotFound","code":404}`))
			return
		}
		w.Write([]byte(`{"apiVersion":"apps/v1","kind":"Deployment","metadata":{"name":"test","namespace":"default"}}`))
	}))
	t.Cleanup(srv.Close)
	s, err := NewSet(&rest.Config{Host: srv.URL})
	assertion.MustNoError(t, err)

	_, err = s.AppsV1.UpdateStatusDeployment(
		t.Context(),
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "test", Namespace: metav1.NamespaceDefault}},
		metav1.UpdateOptions{},
	)
	assertion.MustNoError(t, err)
	_, err = s.AppsV1.GetDeployment(t.Context(), metav1.NamespaceDefault, "test", metav1.GetOptions{})
	if err == nil {
		t.Fatal("expected error")
	}
	_, err = s.CoreV1.ApplyNamespace(t.Context(), &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "test"}}, metav1.ApplyOptions{FieldManager: "test"})
	assertion.MustNoError(t, err)

	spans := sr.Ended()
	assertion.Len(t, spans, 3)

	assertion.Equal(t, "update deployments", spans[0].Name())
	assertion.Equal(t, trace.SpanKindClient, spans[0].SpanKind())
	assertSpanAttributes(t, map[attribute.Key]string{
		"k8s.client.verb":        "update",
		"k8s.client.resource":    "deployments",
		"k8s.client.subresource": "status",
		"k8s.client.namespace":   "default",
		"k8s.client.name":        "test",
	}, spans[0])
	assertion.Equal(t, codes.Unset, spans[0].Status().Code)

	assertion.Equal(t, "get deployments", spans[1].Name())
	assertSpanAttributes(t, map[attribute.Key]string{
		"k8s.client.verb":      "get",
		"k8s.client.resource":  "deployments",
		"k8s.client.namespace": "default",
		"k8s.client.name":      "test",
	}, spans[1])
	assertion.Equal(t, codes.Error, spans[1].Status().Code)
	assertion.Len(t, spans[1].Events(), 1)

	assertion.Equal(t, "patch namespaces", spans[2].Name())
	assertSpanAttributes(t, map[attribute.Key]string{
		"k8s.client.verb":     "patch",
		"k8s.client.resource": "namespaces",
		"k8s.client.name":     "test",
	}, spans[2])
}

func assertSpanAttributes(t *testing.T, expected map[attribute.Key]string, s sdktrace.ReadOnlySpan) {
	t.Helper()

	assertion.Len(t, s.Attributes(), len(expected))
	for _, v := range s.Attributes() {
		assertion.Equal(t, expected[v.Key], v.Value.AsString())
	}
}
