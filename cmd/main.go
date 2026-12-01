/*
Copyright 2026.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"crypto/tls"
	"flag"
	"os"
	"strconv"
	"time"

	// Import all Kubernetes client auth plugins (e.g. Azure, GCP, OIDC, etc.)
	// to ensure that exec-entrypoint and run can make use of them.
	_ "k8s.io/client-go/plugin/pkg/client/auth"

	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/log/zap"
	"sigs.k8s.io/controller-runtime/pkg/metrics/filters"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/webhook"

	bitbucketv1alpha1 "github.com/ada/adak8s-bb-operator/api/v1alpha1"
	"github.com/ada/adak8s-bb-operator/internal/bitbucket"
	"github.com/ada/adak8s-bb-operator/internal/controller"
	// +kubebuilder:scaffold:imports
)

var (
	scheme   = runtime.NewScheme()
	setupLog = ctrl.Log.WithName("setup")
)

func init() {
	utilruntime.Must(clientgoscheme.AddToScheme(scheme))

	utilruntime.Must(bitbucketv1alpha1.AddToScheme(scheme))
	// +kubebuilder:scaffold:scheme
}

// nolint:gocyclo
func main() {
	var metricsAddr string
	var metricsCertPath, metricsCertName, metricsCertKey string
	var webhookCertPath, webhookCertName, webhookCertKey string
	var webhookPort int
	var enableLeaderElection bool
	var probeAddr string
	var secureMetrics bool
	var enableHTTP2 bool
	var tlsOpts []func(*tls.Config)

	// Bitbucket Data Center configuration flags
	var bitbucketURL string
	var bitbucketToken string
	var bitbucketUsername string
	var bitbucketPassword string
	var bitbucketInsecureSkipVerify bool
	var bitbucketTimeout time.Duration
	var prCleanupOnce bool
	var prCleanupNamespace string
	var prCleanupName string

	flag.StringVar(&metricsAddr, "metrics-bind-address", "0", "The address the metrics endpoint binds to. "+
		"Use :8443 for HTTPS or :8080 for HTTP, or leave as 0 to disable the metrics service.")
	flag.StringVar(&probeAddr, "health-probe-bind-address", ":8081", "The address the probe endpoint binds to.")
	flag.BoolVar(&enableLeaderElection, "leader-elect", false,
		"Enable leader election for controller manager. "+
			"Enabling this will ensure there is only one active controller manager.")
	flag.BoolVar(&secureMetrics, "metrics-secure", true,
		"If set, the metrics endpoint is served securely via HTTPS. Use --metrics-secure=false to use HTTP instead.")
	flag.StringVar(&webhookCertPath, "webhook-cert-path", "", "The directory that contains the webhook certificate.")
	flag.StringVar(&webhookCertName, "webhook-cert-name", "tls.crt", "The name of the webhook certificate file.")
	flag.StringVar(&webhookCertKey, "webhook-cert-key", "tls.key", "The name of the webhook key file.")
	flag.IntVar(&webhookPort, "webhook-port", 9443, "Port the webhook server listens on. "+
		"Defaults to 9443. Set -1 to disable the webhook server.")
	flag.StringVar(&metricsCertPath, "metrics-cert-path", "",
		"The directory that contains the metrics server certificate.")
	flag.StringVar(&metricsCertName, "metrics-cert-name", "tls.crt", "The name of the metrics server certificate file.")
	flag.StringVar(&metricsCertKey, "metrics-cert-key", "tls.key", "The name of the metrics server key file.")
	flag.BoolVar(&enableHTTP2, "enable-http2", false,
		"If set, HTTP/2 will be enabled for the metrics and webhook servers")

	// Bitbucket flags
	flag.StringVar(&bitbucketURL, "bitbucket-url", "", "The base URL of the Bitbucket Data Center instance (e.g. https://bitbucket.example.com)")
	flag.StringVar(&bitbucketToken, "bitbucket-token", "", "The HTTP access token for Bitbucket Data Center authentication (Bearer)")
	flag.StringVar(&bitbucketUsername, "bitbucket-username", "", "The username for Bitbucket Data Center basic authentication (optional if token is set)")
	flag.StringVar(&bitbucketPassword, "bitbucket-password", "", "The password for Bitbucket Data Center basic authentication (optional if token is set)")
	flag.BoolVar(&bitbucketInsecureSkipVerify, "bitbucket-insecure-skip-verify", false, "Skip TLS certificate verification when connecting to Bitbucket Data Center")
	flag.DurationVar(&bitbucketTimeout, "bitbucket-timeout", 30*time.Second, "HTTP request timeout for Bitbucket Data Center API calls")
	flag.BoolVar(&prCleanupOnce, "pr-cleanup-once", false, "Run a single PR cleanup pass for a BitbucketPRCleanup resource and exit")
	flag.StringVar(&prCleanupNamespace, "pr-cleanup-namespace", "", "Namespace of the BitbucketPRCleanup resource when --pr-cleanup-once is set")
	flag.StringVar(&prCleanupName, "pr-cleanup-name", "", "Name of the BitbucketPRCleanup resource when --pr-cleanup-once is set")

	opts := zap.Options{
		Development: true,
	}
	opts.BindFlags(flag.CommandLine)
	flag.Parse()

	ctrl.SetLogger(zap.New(zap.UseFlagOptions(&opts)))

	// Allow environment variables (from ConfigMap / Secret) to configure Bitbucket
	if envURL := os.Getenv("BITBUCKET_URL"); envURL != "" && bitbucketURL == "" {
		bitbucketURL = envURL
	}
	if envToken := os.Getenv("BITBUCKET_TOKEN"); envToken != "" && bitbucketToken == "" {
		bitbucketToken = envToken
	}
	if envUser := os.Getenv("BITBUCKET_USERNAME"); envUser != "" && bitbucketUsername == "" {
		bitbucketUsername = envUser
	}
	if envPass := os.Getenv("BITBUCKET_PASSWORD"); envPass != "" && bitbucketPassword == "" {
		bitbucketPassword = envPass
	}
	if envInsecure := os.Getenv("BITBUCKET_INSECURE_SKIP_VERIFY"); envInsecure != "" && !bitbucketInsecureSkipVerify {
		parsed, err := strconv.ParseBool(envInsecure)
		if err != nil {
			setupLog.Error(err, "Invalid BITBUCKET_INSECURE_SKIP_VERIFY value", "value", envInsecure)
			os.Exit(1)
		}
		bitbucketInsecureSkipVerify = parsed
	}
	if envTimeout := os.Getenv("BITBUCKET_TIMEOUT"); envTimeout != "" {
		parsed, err := time.ParseDuration(envTimeout)
		if err != nil {
			setupLog.Error(err, "Invalid BITBUCKET_TIMEOUT value", "value", envTimeout)
			os.Exit(1)
		}
		bitbucketTimeout = parsed
	}

	// Validate Bitbucket configuration
	if bitbucketURL == "" {
		setupLog.Error(nil, "Bitbucket URL is required. Set --bitbucket-url flag or BITBUCKET_URL env var")
		os.Exit(1)
	}
	if bitbucketToken == "" && (bitbucketUsername == "" || bitbucketPassword == "") {
		setupLog.Error(nil, "Bitbucket authentication is required. Set BITBUCKET_TOKEN (recommended) or both BITBUCKET_USERNAME and BITBUCKET_PASSWORD")
		os.Exit(1)
	}

	// Create Bitbucket client
	bbClient := bitbucket.NewClientWithConfig(bitbucket.ClientConfig{
		BaseURL:            bitbucketURL,
		Token:              bitbucketToken,
		Username:           bitbucketUsername,
		Password:           bitbucketPassword,
		InsecureSkipVerify: bitbucketInsecureSkipVerify,
		Timeout:            bitbucketTimeout,
	})

	// One-shot Job mode for BitbucketPRCleanup CronJobs
	if prCleanupOnce {
		if prCleanupNamespace == "" || prCleanupName == "" {
			setupLog.Error(nil, "--pr-cleanup-namespace and --pr-cleanup-name are required with --pr-cleanup-once")
			os.Exit(1)
		}
		k8sClient, err := client.New(ctrl.GetConfigOrDie(), client.Options{Scheme: scheme})
		if err != nil {
			setupLog.Error(err, "Failed to create Kubernetes client")
			os.Exit(1)
		}
		ctx := ctrl.SetupSignalHandler()
		if err := controller.RunPRCleanupOnce(ctx, k8sClient, bbClient, types.NamespacedName{
			Namespace: prCleanupNamespace,
			Name:      prCleanupName,
		}); err != nil {
			setupLog.Error(err, "PR cleanup job failed")
			os.Exit(1)
		}
		return
	}

	// if the enable-http2 flag is false (the default), http/2 should be disabled
	// due to its vulnerabilities. More specifically, disabling http/2 will
	// prevent from being vulnerable to the HTTP/2 Stream Cancellation and
	// Rapid Reset CVEs. For more information see:
	// - https://github.com/advisories/GHSA-qppj-fm5r-hxr3
	// - https://github.com/advisories/GHSA-4374-p667-p6c8
	disableHTTP2 := func(c *tls.Config) {
		setupLog.Info("Disabling HTTP/2")
		c.NextProtos = []string{"http/1.1"}
	}

	if !enableHTTP2 {
		tlsOpts = append(tlsOpts, disableHTTP2)
	}

	// Initial webhook TLS options
	webhookTLSOpts := tlsOpts
	webhookServerOptions := webhook.Options{
		TLSOpts: webhookTLSOpts,
		Port:    webhookPort,
	}

	if len(webhookCertPath) > 0 {
		setupLog.Info("Initializing webhook certificate watcher using provided certificates",
			"webhook-cert-path", webhookCertPath, "webhook-cert-name", webhookCertName, "webhook-cert-key", webhookCertKey)

		webhookServerOptions.CertDir = webhookCertPath
		webhookServerOptions.CertName = webhookCertName
		webhookServerOptions.KeyName = webhookCertKey
	}

	webhookServer := webhook.NewServer(webhookServerOptions)

	// Metrics endpoint is enabled in 'config/default/kustomization.yaml'. The Metrics options configure the server.
	metricsServerOptions := metricsserver.Options{
		BindAddress:   metricsAddr,
		SecureServing: secureMetrics,
		TLSOpts:       tlsOpts,
	}

	if secureMetrics {
		metricsServerOptions.FilterProvider = filters.WithAuthenticationAndAuthorization
	}

	if len(metricsCertPath) > 0 {
		setupLog.Info("Initializing metrics certificate watcher using provided certificates",
			"metrics-cert-path", metricsCertPath, "metrics-cert-name", metricsCertName, "metrics-cert-key", metricsCertKey)

		metricsServerOptions.CertDir = metricsCertPath
		metricsServerOptions.CertName = metricsCertName
		metricsServerOptions.KeyName = metricsCertKey
	}

	mgr, err := ctrl.NewManager(ctrl.GetConfigOrDie(), ctrl.Options{
		Scheme:                 scheme,
		Metrics:                metricsServerOptions,
		WebhookServer:          webhookServer,
		HealthProbeBindAddress: probeAddr,
		LeaderElection:         enableLeaderElection,
		LeaderElectionID:       "445f5819.ada.com",
	})
	if err != nil {
		setupLog.Error(err, "Failed to start manager")
		os.Exit(1)
	}

	if err := (&controller.BitbucketReviewerGroupReconciler{
		Client:          mgr.GetClient(),
		Scheme:          mgr.GetScheme(),
		BitbucketClient: bbClient,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "bitbucketreviewergroup")
		os.Exit(1)
	}
	if err := (&controller.BitbucketDefaultReviewerReconciler{
		Client:          mgr.GetClient(),
		Scheme:          mgr.GetScheme(),
		BitbucketClient: bbClient,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "bitbucketdefaultreviewer")
		os.Exit(1)
	}
	if err := (&controller.BitbucketPRCleanupReconciler{
		Client:          mgr.GetClient(),
		Scheme:          mgr.GetScheme(),
		BitbucketClient: bbClient,
	}).SetupWithManager(mgr); err != nil {
		setupLog.Error(err, "Failed to create controller", "controller", "bitbucketprcleanup")
		os.Exit(1)
	}
	// +kubebuilder:scaffold:builder

	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		setupLog.Error(err, "Failed to set up ready check")
		os.Exit(1)
	}

	setupLog.Info("Starting manager", "bitbucketURL", bitbucketURL)
	if err := mgr.Start(ctrl.SetupSignalHandler()); err != nil {
		setupLog.Error(err, "Failed to run manager")
		os.Exit(1)
	}
}
