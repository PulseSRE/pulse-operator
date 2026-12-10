package controller

// Pulse in Slack (pulse-agent docs/SLACK.md). People sign in from Slack once
// and Pulse answers with their own OpenShift permissions. The agent does the
// work; this reconciler gives it what it needs from the cluster:
//
//   - a Secret it generates once: the key the agent encrypts stored tokens
//     with, and the Slack OAuthClient's secret;
//   - a Service and an edge Route to the agent's sign-in port only (8081),
//     never its API port;
//   - in authMode oauth, a second OAuthClient whose redirect URI is that
//     Route's callback.
//
// Slack's own tokens come from a Secret the person installing Pulse creates
// (spec.slack.existingSecret); the operator only references it. Everything is
// removed again when spec.slack.enabled is turned off.

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/tools/record"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	pulsev1alpha1 "github.com/PulseSRE/pulse-operator/api/v1alpha1"
)

const (
	// slackAuthPort is the agent's sign-in pages listener
	// (PULSE_AGENT_SLACK_AUTH_PORT). It serves only /slack/oauth/start,
	// /slack/oauth/callback and /healthz.
	slackAuthPort = int32(8081)

	slackAuthModeOAuth = "oauth"
	slackAuthModeOIDC  = "oidc"

	slackCallbackPath = "/slack/oauth/callback"
)

var (
	routeGVK       = schema.GroupVersionKind{Group: "route.openshift.io", Version: "v1", Kind: "Route"}
	oauthClientGVK = schema.GroupVersionKind{Group: "oauth.openshift.io", Version: "v1", Kind: "OAuthClient"}
)

type SlackReconciler struct {
	client.Client
	Scheme   *runtime.Scheme
	Recorder record.EventRecorder
}

func slackEnabled(cr *pulsev1alpha1.OpenShiftPulse) bool {
	return cr.Spec.Slack.Enabled != nil && *cr.Spec.Slack.Enabled
}

func slackResourceName(crName string) string { return crName + "-slack-auth" }

func slackInternalSecretName(crName string) string { return crName + "-slack-internal" }

func slackOAuthClientName(crName, crNamespace string) string {
	return oauthClientName(crName, crNamespace) + "-slack"
}

// slackRouteHost is the sign-in Route's host. It is set explicitly, to the
// name the router would have assigned, so the agent's Deployment can carry
// the sign-in URL without waiting for the Route to be admitted.
func slackRouteHost(cr *pulsev1alpha1.OpenShiftPulse, info *ClusterInfo) string {
	if info == nil || info.IngressDomain == "" {
		return ""
	}
	return fmt.Sprintf("%s-%s.%s", slackResourceName(cr.Name), cr.Namespace, info.IngressDomain)
}

// uiRouteHostDefault is the host the router assigns the UI Route when nobody
// set one, used for "Open in Pulse" links in Slack.
func uiRouteHostDefault(cr *pulsev1alpha1.OpenShiftPulse, info *ClusterInfo) string {
	if info == nil || info.IngressDomain == "" {
		return ""
	}
	return fmt.Sprintf("%s-%s.%s", uiResourceName(cr.Name), cr.Namespace, info.IngressDomain)
}

// slackAuthMode is spec.slack.authMode when it names a mode, else the
// cluster's: OIDC when its Authentication is spec.type OIDC (the built-in
// OAuth server is then gone), else the built-in OAuth server.
func slackAuthMode(cr *pulsev1alpha1.OpenShiftPulse, info *ClusterInfo) string {
	switch strings.ToLower(strings.TrimSpace(cr.Spec.Slack.AuthMode)) {
	case slackAuthModeOAuth:
		return slackAuthModeOAuth
	case slackAuthModeOIDC:
		return slackAuthModeOIDC
	}
	if info != nil && strings.EqualFold(info.AuthenticationType, "OIDC") {
		return slackAuthModeOIDC
	}
	return slackAuthModeOAuth
}

func (r *SlackReconciler) reconcileSlack(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse, info *ClusterInfo) (ctrl.Result, error) {
	if !slackEnabled(cr) {
		return ctrl.Result{}, r.removeSlack(ctx, cr)
	}
	mode := slackAuthMode(cr, info)
	if mode := strings.ToLower(strings.TrimSpace(cr.Spec.Slack.AuthMode)); mode != "" &&
		mode != slackAuthModeOAuth && mode != slackAuthModeOIDC {
		recordEvent(r.Recorder, cr, corev1.EventTypeWarning, "SlackAuthModeInvalid",
			"spec.slack.authMode %q is not oauth or oidc; using the cluster's (%s)", cr.Spec.Slack.AuthMode, slackAuthModeFallback(info))
	}
	if cr.Spec.Slack.ExistingSecret == "" {
		recordEvent(r.Recorder, cr, corev1.EventTypeWarning, "SlackNotConfigured",
			"spec.slack.enabled is true but spec.slack.existingSecret is empty: create a Secret with bot-token and app-token and name it there")
	}
	if mode == slackAuthModeOIDC && (cr.Spec.Slack.OIDCIssuer == "" || cr.Spec.Slack.OIDCClientID == "") {
		recordEvent(r.Recorder, cr, corev1.EventTypeWarning, "SlackNotConfigured",
			"Slack sign-in uses external OIDC on this cluster: set spec.slack.oidcIssuer and spec.slack.oidcClientID")
	}

	if err := r.reconcileInternalSecret(ctx, cr); err != nil {
		return ctrl.Result{}, fmt.Errorf("slack secret: %w", err)
	}
	if err := r.reconcileService(ctx, cr); err != nil {
		return ctrl.Result{}, fmt.Errorf("slack service: %w", err)
	}
	host := slackRouteHost(cr, info)
	if host == "" {
		// Without the ingress domain there is no sign-in URL to give Slack
		// users or the OAuthClient. Detection retries; so does this.
		recordEvent(r.Recorder, cr, corev1.EventTypeWarning, "SlackWaiting",
			"Waiting for the cluster's ingress domain to create the Slack sign-in Route")
		return ctrl.Result{RequeueAfter: 30 * time.Second}, nil
	}
	if err := r.reconcileRoute(ctx, cr, host); err != nil {
		return ctrl.Result{}, fmt.Errorf("slack route: %w", err)
	}
	if mode == slackAuthModeOAuth {
		secret, err := r.internalSecretValue(ctx, cr, "oauth-client-secret")
		if err != nil {
			return ctrl.Result{}, fmt.Errorf("slack oauthclient secret: %w", err)
		}
		if err := r.reconcileOAuthClient(ctx, cr, host, secret); err != nil {
			return ctrl.Result{}, fmt.Errorf("slack oauthclient: %w", err)
		}
	} else if err := r.deleteOAuthClient(ctx, cr); err != nil {
		// External OIDC: the cluster has no OAuth server to sign in with.
		return ctrl.Result{}, fmt.Errorf("slack oauthclient cleanup: %w", err)
	}
	return ctrl.Result{}, nil
}

func slackAuthModeFallback(info *ClusterInfo) string {
	if info != nil && strings.EqualFold(info.AuthenticationType, "OIDC") {
		return slackAuthModeOIDC
	}
	return slackAuthModeOAuth
}

// removeSlack deletes what this CR created for Slack, and nothing else with
// the same names (deleteOwned checks the controller reference; the
// cluster-scoped OAuthClient is checked by owner-UID annotation).
func (r *SlackReconciler) removeSlack(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse) error {
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(routeGVK)
	route.SetName(slackResourceName(cr.Name))
	for _, obj := range []client.Object{
		route,
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: slackResourceName(cr.Name)}},
		// The token key goes too: with Slack off, nobody can decrypt the
		// stored tokens, and a later enable mints a new key (people sign in again).
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: slackInternalSecretName(cr.Name)}},
	} {
		// No Route API (a plain Kubernetes test cluster): nothing of ours can exist.
		if err := deleteOwned(ctx, r.Client, obj, cr); err != nil && !meta.IsNoMatchError(err) {
			return fmt.Errorf("remove slack: %w", err)
		}
	}
	return r.deleteOAuthClient(ctx, cr)
}

func (r *SlackReconciler) deleteOAuthClient(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse) error {
	oac := &unstructured.Unstructured{}
	oac.SetGroupVersionKind(oauthClientGVK)
	oac.SetName(slackOAuthClientName(cr.Name, cr.Namespace))
	if err := deleteOwnedClusterScoped(ctx, r.Client, oac, cr); err != nil && !meta.IsNoMatchError(err) {
		return err
	}
	return nil
}

func slackTokenKey() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(b), nil
}

// reconcileInternalSecret creates the token key and OAuthClient secret once
// and keeps them: a new token key would make every stored Slack sign-in
// undecryptable. A key missing from an existing Secret is added.
func (r *SlackReconciler) reconcileInternalSecret(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse) error {
	name := slackInternalSecretName(cr.Name)
	existing := &corev1.Secret{}
	err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: cr.Namespace}, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	missing := map[string]string{}
	if apierrors.IsNotFound(err) || len(existing.Data["token-key"]) == 0 {
		key, genErr := slackTokenKey()
		if genErr != nil {
			return genErr
		}
		missing["token-key"] = key
	}
	if apierrors.IsNotFound(err) || len(existing.Data["oauth-client-secret"]) == 0 {
		secret, genErr := generateToken()
		if genErr != nil {
			return genErr
		}
		missing["oauth-client-secret"] = secret
	}
	if apierrors.IsNotFound(err) {
		desired := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cr.Namespace},
			StringData: missing,
		}
		if setErr := controllerutil.SetControllerReference(cr, desired, r.Scheme); setErr != nil {
			return setErr
		}
		return r.Create(ctx, desired)
	}
	if len(missing) == 0 {
		return nil
	}
	if existing.Data == nil {
		existing.Data = map[string][]byte{}
	}
	for k, v := range missing {
		existing.Data[k] = []byte(v)
	}
	return r.Update(ctx, existing)
}

func (r *SlackReconciler) internalSecretValue(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse, key string) (string, error) {
	secret := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Name: slackInternalSecretName(cr.Name), Namespace: cr.Namespace}, secret); err != nil {
		return "", err
	}
	return string(secret.Data[key]), nil
}

// reconcileService exposes only the sign-in port of the agent pods.
func (r *SlackReconciler) reconcileService(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse) error {
	svc := &corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: slackResourceName(cr.Name), Namespace: cr.Namespace}}
	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, svc, func() error {
		if setErr := controllerutil.SetControllerReference(cr, svc, r.Scheme); setErr != nil {
			return setErr
		}
		svc.Spec.Type = corev1.ServiceTypeClusterIP
		svc.Spec.Selector = map[string]string{"app": agentResourceName(cr.Name)}
		svc.Spec.Ports = []corev1.ServicePort{{
			Name: "slack-auth", Port: slackAuthPort, TargetPort: intstr.FromInt32(slackAuthPort), Protocol: corev1.ProtocolTCP,
		}}
		return nil
	})
	return err
}

// reconcileRoute: edge TLS to the sign-in Service, plain HTTP redirected.
// Only the fields set here are managed; anything else on the Route (a custom
// certificate, say) is left alone.
func (r *SlackReconciler) reconcileRoute(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse, host string) error {
	name := slackResourceName(cr.Name)
	route := &unstructured.Unstructured{}
	route.SetGroupVersionKind(routeGVK)
	err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: cr.Namespace}, route)
	creating := apierrors.IsNotFound(err)
	if err != nil && !creating {
		return err
	}
	if creating {
		route = &unstructured.Unstructured{}
		route.SetGroupVersionKind(routeGVK)
		route.SetName(name)
		route.SetNamespace(cr.Namespace)
		if setErr := controllerutil.SetControllerReference(cr, route, r.Scheme); setErr != nil {
			return setErr
		}
	} else if !metav1.IsControlledBy(route, cr) {
		return fmt.Errorf("route %s exists and is not owned by this OpenShiftPulse", name)
	}
	fields := []struct {
		value interface{}
		path  []string
	}{
		{host, []string{"spec", "host"}},
		{map[string]interface{}{"kind": "Service", "name": name, "weight": int64(100)}, []string{"spec", "to"}},
		{int64(slackAuthPort), []string{"spec", "port", "targetPort"}},
		{"edge", []string{"spec", "tls", "termination"}},
		{"Redirect", []string{"spec", "tls", "insecureEdgeTerminationPolicy"}},
	}
	for _, f := range fields {
		if setErr := unstructured.SetNestedField(route.Object, f.value, f.path...); setErr != nil {
			return fmt.Errorf("set route %s: %w", strings.Join(f.path, "."), setErr)
		}
	}
	if creating {
		return r.Create(ctx, route)
	}
	return r.Update(ctx, route)
}

// reconcileOAuthClient is the Slack sign-in's own OAuthClient: redirect only
// to the sign-in Route's callback, consent prompted once per person (as for
// the UI's), and the token lifetime from spec.slack.tokenLifetimeSeconds.
func (r *SlackReconciler) reconcileOAuthClient(ctx context.Context, cr *pulsev1alpha1.OpenShiftPulse, host, secret string) error {
	if secret == "" {
		return fmt.Errorf("the generated OAuthClient secret is empty")
	}
	name := slackOAuthClientName(cr.Name, cr.Namespace)
	oac := &unstructured.Unstructured{}
	oac.SetGroupVersionKind(oauthClientGVK)
	err := r.Get(ctx, types.NamespacedName{Name: name}, oac)
	creating := apierrors.IsNotFound(err)
	if err != nil && !creating {
		return err
	}
	if creating {
		oac = &unstructured.Unstructured{}
		oac.SetGroupVersionKind(oauthClientGVK)
		oac.SetName(name)
		oac.SetAnnotations(clusterScopedAnnotations(cr))
	} else if oac.GetAnnotations()[annotationOwnerUID] != string(cr.UID) {
		return fmt.Errorf("OAuthClient %s exists and belongs to another OpenShiftPulse", name)
	}
	if setErr := unstructured.SetNestedField(oac.Object, secret, "secret"); setErr != nil {
		return setErr
	}
	if setErr := unstructured.SetNestedStringSlice(oac.Object, []string{"https://" + host + slackCallbackPath}, "redirectURIs"); setErr != nil {
		return setErr
	}
	if setErr := unstructured.SetNestedField(oac.Object, oauthGrantMethod, "grantMethod"); setErr != nil {
		return setErr
	}
	if lifetime := cr.Spec.Slack.TokenLifetimeSeconds; lifetime > 0 {
		if setErr := unstructured.SetNestedField(oac.Object, int64(lifetime), "accessTokenMaxAgeSeconds"); setErr != nil {
			return setErr
		}
	} else {
		unstructured.RemoveNestedField(oac.Object, "accessTokenMaxAgeSeconds")
	}
	if creating {
		return r.Create(ctx, oac)
	}
	return r.Update(ctx, oac)
}

func secretEnv(name, secret, key string, optional bool) corev1.EnvVar {
	sel := &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: secret}, Key: key}
	if optional {
		sel.Optional = &optional
	}
	return corev1.EnvVar{Name: name, ValueFrom: &corev1.EnvVarSource{SecretKeyRef: sel}}
}

// slackEnv is the agent's PULSE_AGENT_SLACK_* settings. The notification
// webhook is wired whenever existingSecret is set (chat need not be on); the
// rest only while spec.slack.enabled.
func slackEnv(cr *pulsev1alpha1.OpenShiftPulse, info *ClusterInfo) []corev1.EnvVar {
	s := cr.Spec.Slack
	// Nothing at all unless Slack is configured: an install that never uses
	// Slack keeps exactly the Deployment it had.
	if s.ExistingSecret == "" && !slackEnabled(cr) {
		return nil
	}
	var env []corev1.EnvVar
	if s.ExistingSecret != "" {
		env = append(env, secretEnv("PULSE_AGENT_SLACK_WEBHOOK_URL", s.ExistingSecret, "webhook-url", true))
	}
	if ui := uiRouteHostDefault(cr, info); ui != "" {
		env = append(env, corev1.EnvVar{Name: "PULSE_AGENT_SLACK_PULSE_URL", Value: "https://" + ui})
	}
	if !slackEnabled(cr) {
		return env
	}
	mode := slackAuthMode(cr, info)
	internal := slackInternalSecretName(cr.Name)
	env = append(env,
		corev1.EnvVar{Name: "PULSE_AGENT_SLACK_ENABLED", Value: "true"},
		corev1.EnvVar{Name: "PULSE_AGENT_SLACK_AUTH_MODE", Value: mode},
		corev1.EnvVar{Name: "PULSE_AGENT_SLACK_AUTH_PORT", Value: fmt.Sprintf("%d", slackAuthPort)},
		corev1.EnvVar{Name: "PULSE_AGENT_SLACK_ALLOWED_CHANNELS", Value: strings.Join(s.AllowedChannels, ",")},
		secretEnv("PULSE_AGENT_SLACK_TOKEN_KEY", internal, "token-key", false),
	)
	if s.ExistingSecret != "" {
		// Optional so a Secret missing a key leaves the agent running and
		// saying which setting is missing, rather than a pod that won't start.
		env = append(env,
			secretEnv("PULSE_AGENT_SLACK_BOT_TOKEN", s.ExistingSecret, "bot-token", true),
			secretEnv("PULSE_AGENT_SLACK_APP_TOKEN", s.ExistingSecret, "app-token", true),
		)
	}
	if host := slackRouteHost(cr, info); host != "" {
		env = append(env, corev1.EnvVar{Name: "PULSE_AGENT_SLACK_AUTH_URL", Value: "https://" + host})
	}
	if mode == slackAuthModeOIDC {
		env = append(env,
			corev1.EnvVar{Name: "PULSE_AGENT_SLACK_CLIENT_ID", Value: s.OIDCClientID},
			corev1.EnvVar{Name: "PULSE_AGENT_SLACK_OIDC_ISSUER", Value: s.OIDCIssuer},
		)
		if s.ExistingSecret != "" {
			env = append(env, secretEnv("PULSE_AGENT_SLACK_CLIENT_SECRET", s.ExistingSecret, "oidc-client-secret", true))
		}
	} else {
		env = append(env,
			corev1.EnvVar{Name: "PULSE_AGENT_SLACK_CLIENT_ID", Value: slackOAuthClientName(cr.Name, cr.Namespace)},
			secretEnv("PULSE_AGENT_SLACK_CLIENT_SECRET", internal, "oauth-client-secret", false),
		)
	}
	return env
}
