package controller

import (
	"context"
	"fmt"

	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"

	pulsev1alpha1 "github.com/PulseSRE/pulse-operator/api/v1alpha1"
)

// reconcileNetworkPolicies creates or updates three NetworkPolicies:
//   - {name}-openshiftpulse: protects the UI pod
//   - {name}-pg-access: protects PostgreSQL
//   - {name}-agent-access: protects the agent pod
func (r *OpenShiftPulseReconciler) reconcileNetworkPolicies(ctx context.Context, pulse *pulsev1alpha1.OpenShiftPulse) error {
	if err := r.reconcileUIPodNetworkPolicy(ctx, pulse); err != nil {
		return fmt.Errorf("ui network policy: %w", err)
	}
	if err := r.reconcilePGNetworkPolicy(ctx, pulse); err != nil {
		return fmt.Errorf("pg network policy: %w", err)
	}
	if err := r.reconcileAgentNetworkPolicy(ctx, pulse); err != nil {
		return fmt.Errorf("agent network policy: %w", err)
	}
	return nil
}

func (r *OpenShiftPulseReconciler) reconcileUIPodNetworkPolicy(ctx context.Context, pulse *pulsev1alpha1.OpenShiftPulse) error {
	name := pulse.Name + "-openshiftpulse"
	uiApp := pulse.Name + "-openshiftpulse"

	tcpProto := corev1.ProtocolTCP
	port8443 := intstr.FromInt(8443)

	ingress := []networkingv1.NetworkPolicyIngressRule{
		// The OpenShift router, wherever it runs.
		{
			From: []networkingv1.NetworkPolicyPeer{
				// Router pods on the pod network (cloud LoadBalancerService).
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"network.openshift.io/policy-group": "ingress",
						},
					},
				},
				// Router pods on the host network (endpointPublishingStrategy:
				// HostNetwork, the default on bare metal, vSphere and SNO).
				// Their traffic arrives from the node, not from
				// openshift-ingress, so the rule above does not match it and
				// the Route returns 503. This is the label OpenShift documents
				// for admitting host-network traffic. It reaches only 8443,
				// which is oauth-proxy and requires login.
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"policy-group.network.openshift.io/host-network": "",
						},
					},
				},
			},
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcpProto, Port: &port8443},
			},
		},
		// NOTE: there used to be a "same-namespace pods" rule here using an
		// empty PodSelector{}, which matches ALL pods in the namespace rather
		// than a scoped subset. Nothing in this operator's traffic pattern
		// needs sibling pods to call into the UI (nginx/oauth-proxy only ever
		// makes outbound calls to the agent and the Kubernetes API), so it was
		// removed rather than narrowed. Re-add it scoped to a specific
		// PodSelector if a real caller shows up.
		// No user-workload-monitoring rule here. It used to admit that
		// namespace to nginx on 8080 behind oauth-proxy's back, and nginx adds
		// the agent's shared credential to /api/agent/ and passes identity
		// headers through, so a pod there could act as any user. Nothing
		// scrapes the UI: the ServiceMonitor targets the agent only.
	}
	// The render listener, from the render pod only (render_reconciler.go).
	// The main listener on 8080 stays unreachable from it: that is the one
	// whose /api/agent/ route carries the agent's credential.
	if renderEnabled(pulse) {
		portRender := intstr.FromInt32(uiRenderPort)
		ingress = append(ingress, networkingv1.NetworkPolicyIngressRule{
			From: []networkingv1.NetworkPolicyPeer{{
				PodSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"app": renderResourceName(pulse.Name)},
				},
			}},
			Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcpProto, Port: &portRender}},
		})
	}
	egress := []networkingv1.NetworkPolicyEgressRule{{}}
	policyTypes := []networkingv1.PolicyType{
		networkingv1.PolicyTypeIngress,
		networkingv1.PolicyTypeEgress,
	}

	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: pulse.Namespace,
		},
	}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, np, func() error {
		np.Spec.PodSelector = metav1.LabelSelector{
			MatchLabels: map[string]string{"app": uiApp},
		}
		np.Spec.PolicyTypes = policyTypes
		np.Spec.Ingress = ingress
		np.Spec.Egress = egress
		return controllerutil.SetControllerReference(pulse, np, r.Scheme)
	})
	return err
}

func (r *OpenShiftPulseReconciler) reconcilePGNetworkPolicy(ctx context.Context, pulse *pulsev1alpha1.OpenShiftPulse) error {
	name := pulse.Name + "-pg-access"
	agentApp := pulse.Name + "-openshift-sre-agent"

	tcpProto := corev1.ProtocolTCP
	port5432 := intstr.FromInt(5432)

	peers := []networkingv1.NetworkPolicyPeer{{
		PodSelector: &metav1.LabelSelector{
			MatchLabels: map[string]string{"app": agentApp},
		},
	}}
	if temporalEnabled(pulse) {
		peers = append(peers, networkingv1.NetworkPolicyPeer{
			PodSelector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": temporalResourceName(pulse.Name)},
			},
		})
	}

	ingress := []networkingv1.NetworkPolicyIngressRule{
		{
			From: peers,
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcpProto, Port: &port5432},
			},
		},
	}

	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: pulse.Namespace,
		},
	}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, np, func() error {
		// The PostgreSQL pods carry pgLabels (app.kubernetes.io/*), never an
		// "app" label. Selecting on "app" matched no pod at all, so the policy
		// existed and protected nothing: every pod in the cluster could reach
		// 5432. Select on exactly what the StatefulSet stamps on its pods.
		np.Spec.PodSelector = metav1.LabelSelector{
			MatchLabels: pgLabels(pulse.Name),
		}
		np.Spec.PolicyTypes = []networkingv1.PolicyType{
			networkingv1.PolicyTypeIngress,
		}
		np.Spec.Ingress = ingress
		return controllerutil.SetControllerReference(pulse, np, r.Scheme)
	})
	return err
}

// reconcileAgentNetworkPolicy restricts ingress to the agent pod (app:
// {name}-openshift-sre-agent, port 8080) to only the callers that legitimately
// reach it: the UI pod (nginx proxies /api/agent/ and the WebSocket endpoints
// there — see ui_reconciler.go's nginx ConfigMap) and the user-workload-monitoring
// namespace (the agent's ServiceMonitor — see monitoring_reconciler.go — scrapes
// this same port). The agent's own outbound calls (to the MCP server via
// PULSE_MCP_URL, PostgreSQL, the Kubernetes API, and the configured AI backend)
// are all egress, not ingress, so this policy — like the PG one above — only
// restricts PolicyTypeIngress and leaves egress unmanaged.
//
// Note: only the agent calls the MCP server (PULSE_MCP_URL is injected into the
// agent's Deployment, never the reverse), so the MCP pod is not added as an
// ingress peer here. The MCP server's own NetworkPolicy (restricting ingress to
// the agent pod) is reconciled by MCPReconciler.
func (r *OpenShiftPulseReconciler) reconcileAgentNetworkPolicy(ctx context.Context, pulse *pulsev1alpha1.OpenShiftPulse) error {
	name := pulse.Name + "-agent-access"
	agentApp := pulse.Name + "-openshift-sre-agent"
	uiApp := pulse.Name + "-openshiftpulse"

	tcpProto := corev1.ProtocolTCP
	port8080 := intstr.FromInt(8080)

	ingress := []networkingv1.NetworkPolicyIngressRule{
		{
			From: []networkingv1.NetworkPolicyPeer{
				{
					PodSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{"app": uiApp},
					},
				},
			},
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcpProto, Port: &port8080},
			},
		},
		// user-workload-monitoring scrape (see monitoring_reconciler.go's ServiceMonitor).
		{
			From: []networkingv1.NetworkPolicyPeer{
				{
					NamespaceSelector: &metav1.LabelSelector{
						MatchLabels: map[string]string{
							"kubernetes.io/metadata.name": "openshift-user-workload-monitoring",
						},
					},
				},
			},
			Ports: []networkingv1.NetworkPolicyPort{
				{Protocol: &tcpProto, Port: &port8080},
			},
		},
	}

	// Slack sign-in pages (slack_reconciler.go): the router may reach the
	// agent's sign-in port, never its API port, and only while Slack is on.
	// Same two router peers as the UI policy above (pod network and host
	// network).
	if slackEnabled(pulse) {
		slackPort := intstr.FromInt32(slackAuthPort)
		ingress = append(ingress, networkingv1.NetworkPolicyIngressRule{
			From: []networkingv1.NetworkPolicyPeer{
				{NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"network.openshift.io/policy-group": "ingress"},
				}},
				{NamespaceSelector: &metav1.LabelSelector{
					MatchLabels: map[string]string{"policy-group.network.openshift.io/host-network": ""},
				}},
			},
			Ports: []networkingv1.NetworkPolicyPort{{Protocol: &tcpProto, Port: &slackPort}},
		})
	}

	np := &networkingv1.NetworkPolicy{
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: pulse.Namespace,
		},
	}

	_, err := controllerutil.CreateOrUpdate(ctx, r.Client, np, func() error {
		np.Spec.PodSelector = metav1.LabelSelector{
			MatchLabels: map[string]string{"app": agentApp},
		}
		np.Spec.PolicyTypes = []networkingv1.PolicyType{
			networkingv1.PolicyTypeIngress,
		}
		np.Spec.Ingress = ingress
		return controllerutil.SetControllerReference(pulse, np, r.Scheme)
	})
	return err
}
