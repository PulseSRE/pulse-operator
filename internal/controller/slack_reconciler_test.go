package controller

import (
	"context"
	"encoding/base64"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	pulsev1alpha1 "github.com/PulseSRE/pulse-operator/api/v1alpha1"
)

func slackEnvMap(env []corev1.EnvVar) map[string]corev1.EnvVar {
	m := map[string]corev1.EnvVar{}
	for _, e := range env {
		m[e.Name] = e
	}
	return m
}

var _ = Describe("SlackReconciler", func() {
	const namespace = "default"
	on, off := true, false
	info := &ClusterInfo{IngressDomain: "apps.example.com"}

	var (
		ctx context.Context
		sr  *SlackReconciler
	)

	BeforeEach(func() {
		ctx = testCtx
		sr = &SlackReconciler{Client: k8sClient, Scheme: testScheme}
	})

	newCR := func(name string, slack pulsev1alpha1.SlackConfig) *pulsev1alpha1.OpenShiftPulse {
		cr := &pulsev1alpha1.OpenShiftPulse{
			ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace},
			Spec:       pulsev1alpha1.OpenShiftPulseSpec{Slack: slack},
		}
		Expect(k8sClient.Create(ctx, cr)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, cr) })
		return cr
	}

	getRoute := func(cr *pulsev1alpha1.OpenShiftPulse) (*unstructured.Unstructured, error) {
		route := &unstructured.Unstructured{}
		route.SetGroupVersionKind(routeGVK)
		err := k8sClient.Get(ctx, types.NamespacedName{Name: slackResourceName(cr.Name), Namespace: namespace}, route)
		return route, err
	}
	getOAC := func(cr *pulsev1alpha1.OpenShiftPulse) (*unstructured.Unstructured, error) {
		oac := &unstructured.Unstructured{}
		oac.SetGroupVersionKind(oauthClientGVK)
		err := k8sClient.Get(ctx, types.NamespacedName{Name: slackOAuthClientName(cr.Name, cr.Namespace)}, oac)
		return oac, err
	}
	getSecret := func(cr *pulsev1alpha1.OpenShiftPulse) (*corev1.Secret, error) {
		s := &corev1.Secret{}
		err := k8sClient.Get(ctx, types.NamespacedName{Name: slackInternalSecretName(cr.Name), Namespace: namespace}, s)
		return s, err
	}
	cleanupOAC := func(cr *pulsev1alpha1.OpenShiftPulse) {
		DeferCleanup(func() {
			if oac, err := getOAC(cr); err == nil {
				_ = k8sClient.Delete(ctx, oac)
			}
		})
	}

	It("creates nothing while Slack is off", func() {
		cr := newCR("slack-off", pulsev1alpha1.SlackConfig{})
		_, err := sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())
		_, err = getSecret(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		_, err = getRoute(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		_, err = getOAC(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})

	It("leaves a user's own Secret with the Slack name alone while Slack is off", func() {
		cr := newCR("slack-user-obj", pulsev1alpha1.SlackConfig{Enabled: &off})
		mine := &corev1.Secret{
			ObjectMeta: metav1.ObjectMeta{Name: slackInternalSecretName(cr.Name), Namespace: namespace},
			StringData: map[string]string{"k": "v"},
		}
		Expect(k8sClient.Create(ctx, mine)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, mine) })
		_, err := sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())
		_, err = getSecret(cr)
		Expect(err).NotTo(HaveOccurred())
	})

	It("creates the key Secret, sign-in Service, Route and OAuthClient", func() {
		cr := newCR("slack-on", pulsev1alpha1.SlackConfig{Enabled: &on, ExistingSecret: "slack-creds", TokenLifetimeSeconds: 604800})
		cleanupOAC(cr)
		_, err := sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())

		secret, err := getSecret(cr)
		Expect(err).NotTo(HaveOccurred())
		key, err := base64.StdEncoding.DecodeString(string(secret.Data["token-key"]))
		Expect(err).NotTo(HaveOccurred())
		Expect(key).To(HaveLen(32))
		Expect(secret.Data["oauth-client-secret"]).NotTo(BeEmpty())
		Expect(metav1.IsControlledBy(secret, cr)).To(BeTrue())

		svc := &corev1.Service{}
		Expect(k8sClient.Get(ctx, types.NamespacedName{Name: slackResourceName(cr.Name), Namespace: namespace}, svc)).To(Succeed())
		Expect(svc.Spec.Selector).To(Equal(map[string]string{"app": agentResourceName(cr.Name)}))
		Expect(svc.Spec.Ports).To(HaveLen(1))
		Expect(svc.Spec.Ports[0].Port).To(Equal(slackAuthPort))

		route, err := getRoute(cr)
		Expect(err).NotTo(HaveOccurred())
		host, _, _ := unstructured.NestedString(route.Object, "spec", "host")
		Expect(host).To(Equal("slack-on-slack-auth-default.apps.example.com"))
		target, _, _ := unstructured.NestedFieldNoCopy(route.Object, "spec", "port", "targetPort")
		Expect(target).To(BeEquivalentTo(slackAuthPort))
		term, _, _ := unstructured.NestedString(route.Object, "spec", "tls", "termination")
		Expect(term).To(Equal("edge"))
		toName, _, _ := unstructured.NestedString(route.Object, "spec", "to", "name")
		Expect(toName).To(Equal(slackResourceName(cr.Name)))

		oac, err := getOAC(cr)
		Expect(err).NotTo(HaveOccurred())
		uris, _, _ := unstructured.NestedStringSlice(oac.Object, "redirectURIs")
		Expect(uris).To(Equal([]string{"https://slack-on-slack-auth-default.apps.example.com/slack/oauth/callback"}))
		grant, _, _ := unstructured.NestedString(oac.Object, "grantMethod")
		Expect(grant).To(Equal("prompt"))
		oacSecret, _, _ := unstructured.NestedString(oac.Object, "secret")
		Expect(oacSecret).To(Equal(string(secret.Data["oauth-client-secret"])))
		maxAge, _, _ := unstructured.NestedFieldNoCopy(oac.Object, "accessTokenMaxAgeSeconds")
		Expect(maxAge).To(BeEquivalentTo(604800))
		Expect(oac.GetAnnotations()[annotationOwnerUID]).To(Equal(string(cr.UID)))
	})

	It("keeps the token key across reconciles, so stored sign-ins stay readable", func() {
		cr := newCR("slack-stable", pulsev1alpha1.SlackConfig{Enabled: &on})
		cleanupOAC(cr)
		_, err := sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())
		first, _ := getSecret(cr)
		_, err = sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())
		second, _ := getSecret(cr)
		Expect(second.Data["token-key"]).To(Equal(first.Data["token-key"]))
		Expect(second.Data["oauth-client-secret"]).To(Equal(first.Data["oauth-client-secret"]))
	})

	It("creates no OAuthClient for external OIDC, and removes one left from oauth mode", func() {
		cr := newCR("slack-oidc", pulsev1alpha1.SlackConfig{Enabled: &on, AuthMode: "oauth"})
		cleanupOAC(cr)
		_, err := sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())
		_, err = getOAC(cr)
		Expect(err).NotTo(HaveOccurred())

		cr.Spec.Slack.AuthMode = "oidc"
		cr.Spec.Slack.OIDCIssuer = "https://idp.example.com"
		cr.Spec.Slack.OIDCClientID = "pulse"
		_, err = sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())
		_, err = getOAC(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		_, err = getRoute(cr)
		Expect(err).NotTo(HaveOccurred())
	})

	It("removes everything it created when Slack is turned off", func() {
		cr := newCR("slack-toggle", pulsev1alpha1.SlackConfig{Enabled: &on})
		cleanupOAC(cr)
		_, err := sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())

		cr.Spec.Slack.Enabled = &off
		_, err = sr.reconcileSlack(ctx, cr, info)
		Expect(err).NotTo(HaveOccurred())
		_, err = getSecret(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		_, err = getRoute(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		_, err = getOAC(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
		err = k8sClient.Get(ctx, types.NamespacedName{Name: slackResourceName(cr.Name), Namespace: namespace}, &corev1.Service{})
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})

	It("waits for the ingress domain before creating the Route", func() {
		cr := newCR("slack-nodomain", pulsev1alpha1.SlackConfig{Enabled: &on})
		result, err := sr.reconcileSlack(ctx, cr, &ClusterInfo{})
		Expect(err).NotTo(HaveOccurred())
		Expect(result.RequeueAfter).To(BeNumerically(">", 0))
		_, err = getSecret(cr)
		Expect(err).NotTo(HaveOccurred())
		_, err = getRoute(cr)
		Expect(apierrors.IsNotFound(err)).To(BeTrue())
	})

	It("refuses to take over an OAuthClient another OpenShiftPulse owns", func() {
		cr := newCR("slack-taken", pulsev1alpha1.SlackConfig{Enabled: &on})
		other := &unstructured.Unstructured{}
		other.SetGroupVersionKind(oauthClientGVK)
		other.SetName(slackOAuthClientName(cr.Name, cr.Namespace))
		other.SetAnnotations(map[string]string{annotationOwnerUID: "someone-else"})
		Expect(unstructured.SetNestedField(other.Object, "s", "secret")).To(Succeed())
		Expect(k8sClient.Create(ctx, other)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, other) })
		_, err := sr.reconcileSlack(ctx, cr, info)
		Expect(err).To(HaveOccurred())
		Expect(err.Error()).To(ContainSubstring("belongs to another OpenShiftPulse"))
	})
})

var _ = Describe("Slack settings for the agent", func() {
	on := true
	info := &ClusterInfo{IngressDomain: "apps.example.com"}
	cr := func(slack pulsev1alpha1.SlackConfig) *pulsev1alpha1.OpenShiftPulse {
		return &pulsev1alpha1.OpenShiftPulse{
			ObjectMeta: metav1.ObjectMeta{Name: "pulse", Namespace: "openshiftpulse"},
			Spec:       pulsev1alpha1.OpenShiftPulseSpec{Slack: slack},
		}
	}

	It("chooses the auth mode from the spec, then the cluster", func() {
		Expect(slackAuthMode(cr(pulsev1alpha1.SlackConfig{}), &ClusterInfo{})).To(Equal("oauth"))
		Expect(slackAuthMode(cr(pulsev1alpha1.SlackConfig{}), &ClusterInfo{AuthenticationType: "OIDC"})).To(Equal("oidc"))
		Expect(slackAuthMode(cr(pulsev1alpha1.SlackConfig{AuthMode: "oauth"}), &ClusterInfo{AuthenticationType: "OIDC"})).To(Equal("oauth"))
		Expect(slackAuthMode(cr(pulsev1alpha1.SlackConfig{AuthMode: " OIDC "}), nil)).To(Equal("oidc"))
		Expect(slackAuthMode(cr(pulsev1alpha1.SlackConfig{AuthMode: "saml"}), nil)).To(Equal("oauth"))
	})

	It("wires only the notification webhook while chat is off", func() {
		env := slackEnvMap(slackEnv(cr(pulsev1alpha1.SlackConfig{ExistingSecret: "slack-creds"}), info))
		Expect(env).To(HaveKey("PULSE_AGENT_SLACK_WEBHOOK_URL"))
		Expect(*env["PULSE_AGENT_SLACK_WEBHOOK_URL"].ValueFrom.SecretKeyRef.Optional).To(BeTrue())
		Expect(env).NotTo(HaveKey("PULSE_AGENT_SLACK_ENABLED"))
		Expect(env).NotTo(HaveKey("PULSE_AGENT_SLACK_BOT_TOKEN"))
	})

	It("leaves an install that doesn't use Slack exactly as it was", func() {
		Expect(slackEnv(cr(pulsev1alpha1.SlackConfig{}), info)).To(BeEmpty())
	})

	It("links notifications to the UI Route", func() {
		env := slackEnvMap(slackEnv(cr(pulsev1alpha1.SlackConfig{ExistingSecret: "slack-creds"}), info))
		Expect(env["PULSE_AGENT_SLACK_PULSE_URL"].Value).To(Equal("https://pulse-openshiftpulse-openshiftpulse.apps.example.com"))
	})

	It("wires chat with the built-in OAuth server", func() {
		env := slackEnvMap(slackEnv(cr(pulsev1alpha1.SlackConfig{
			Enabled: &on, ExistingSecret: "slack-creds", AllowedChannels: []string{"C1", "C2"},
		}), info))
		Expect(env["PULSE_AGENT_SLACK_ENABLED"].Value).To(Equal("true"))
		Expect(env["PULSE_AGENT_SLACK_AUTH_MODE"].Value).To(Equal("oauth"))
		Expect(env["PULSE_AGENT_SLACK_AUTH_PORT"].Value).To(Equal("8081"))
		Expect(env["PULSE_AGENT_SLACK_ALLOWED_CHANNELS"].Value).To(Equal("C1,C2"))
		Expect(env["PULSE_AGENT_SLACK_AUTH_URL"].Value).To(Equal("https://pulse-slack-auth-openshiftpulse.apps.example.com"))
		Expect(env["PULSE_AGENT_SLACK_CLIENT_ID"].Value).To(Equal(slackOAuthClientName("pulse", "openshiftpulse")))
		Expect(env["PULSE_AGENT_SLACK_CLIENT_SECRET"].ValueFrom.SecretKeyRef.Name).To(Equal("pulse-slack-internal"))
		Expect(env["PULSE_AGENT_SLACK_TOKEN_KEY"].ValueFrom.SecretKeyRef.Key).To(Equal("token-key"))
		Expect(env["PULSE_AGENT_SLACK_BOT_TOKEN"].ValueFrom.SecretKeyRef.Name).To(Equal("slack-creds"))
		Expect(env["PULSE_AGENT_SLACK_APP_TOKEN"].ValueFrom.SecretKeyRef.Key).To(Equal("app-token"))
		Expect(env).NotTo(HaveKey("PULSE_AGENT_SLACK_OIDC_ISSUER"))
	})

	It("wires chat with external OIDC", func() {
		env := slackEnvMap(slackEnv(cr(pulsev1alpha1.SlackConfig{
			Enabled: &on, ExistingSecret: "slack-creds", AuthMode: "oidc",
			OIDCIssuer: "https://idp.example.com", OIDCClientID: "pulse-slack",
		}), info))
		Expect(env["PULSE_AGENT_SLACK_AUTH_MODE"].Value).To(Equal("oidc"))
		Expect(env["PULSE_AGENT_SLACK_CLIENT_ID"].Value).To(Equal("pulse-slack"))
		Expect(env["PULSE_AGENT_SLACK_OIDC_ISSUER"].Value).To(Equal("https://idp.example.com"))
		Expect(env["PULSE_AGENT_SLACK_CLIENT_SECRET"].ValueFrom.SecretKeyRef.Name).To(Equal("slack-creds"))
		Expect(env["PULSE_AGENT_SLACK_CLIENT_SECRET"].ValueFrom.SecretKeyRef.Key).To(Equal("oidc-client-secret"))
	})

	It("opens the sign-in port on the agent only while Slack is on", func() {
		Expect(agentContainerPorts(cr(pulsev1alpha1.SlackConfig{}))).To(HaveLen(1))
		ports := agentContainerPorts(cr(pulsev1alpha1.SlackConfig{Enabled: &on}))
		Expect(ports).To(HaveLen(2))
		Expect(ports[1].ContainerPort).To(Equal(slackAuthPort))
	})
})

var _ = Describe("Agent NetworkPolicy with Slack", func() {
	const namespace = "default"
	on := true

	slackRule := func(np *networkingv1.NetworkPolicy) bool {
		for _, rule := range np.Spec.Ingress {
			for _, p := range rule.Ports {
				if p.Port != nil && p.Port.IntValue() == int(slackAuthPort) {
					return true
				}
			}
		}
		return false
	}

	It("lets the router reach the sign-in port only while Slack is on", func() {
		ctx := testCtx
		rootRecon := &OpenShiftPulseReconciler{Client: k8sClient, Scheme: testScheme}
		cr := &pulsev1alpha1.OpenShiftPulse{ObjectMeta: metav1.ObjectMeta{Name: "np-slack", Namespace: namespace}}
		Expect(k8sClient.Create(ctx, cr)).To(Succeed())
		DeferCleanup(func() { _ = k8sClient.Delete(ctx, cr) })

		Expect(rootRecon.reconcileAgentNetworkPolicy(ctx, cr)).To(Succeed())
		np := &networkingv1.NetworkPolicy{}
		key := types.NamespacedName{Name: cr.Name + "-agent-access", Namespace: namespace}
		Expect(k8sClient.Get(ctx, key, np)).To(Succeed())
		Expect(slackRule(np)).To(BeFalse())

		cr.Spec.Slack.Enabled = &on
		Expect(rootRecon.reconcileAgentNetworkPolicy(ctx, cr)).To(Succeed())
		Expect(k8sClient.Get(ctx, key, np)).To(Succeed())
		Expect(slackRule(np)).To(BeTrue())
		for _, rule := range np.Spec.Ingress {
			for _, p := range rule.Ports {
				// the API port is never opened to the router
				if p.Port.IntValue() == int(agentPort) {
					for _, peer := range rule.From {
						if peer.NamespaceSelector != nil {
							Expect(peer.NamespaceSelector.MatchLabels).NotTo(HaveKey("network.openshift.io/policy-group"))
						}
					}
				}
			}
		}
	})
})
