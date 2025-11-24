package main

import (
	"bufio"
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	observerpb "github.com/cilium/cilium/api/v1/observer"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/clientcmd"
	"k8s.io/client-go/util/homedir"
	metricsclientset "k8s.io/metrics/pkg/client/clientset/versioned"
)

var debugLog *log.Logger

// FlowInfo represents a network flow for display
type FlowInfo struct {
	Time        string
	Source      string
	SourceIP    string
	SourcePort  uint32
	Destination string
	DestIP      string
	DestPort    uint32
	Protocol    string
	Verdict     string
	Summary     string
	TCPFlags    string
	TrafficDir  string // "→" for outbound, "←" for inbound
}

// EventInfo represents a Kubernetes event for display
type EventInfo struct {
	Time    string
	Type    string
	Reason  string
	Object  string
	Message string
}

// MetricsInfo represents resource usage metrics for a pod
type MetricsInfo struct {
	PodName       string
	Namespace     string
	Containers    []ContainerMetrics
	TotalCPU      string
	TotalMemory   string
	CPULimit      string
	MemoryLimit   string
	CPUPercent    float64
	MemoryPercent float64
}

// ContainerMetrics represents metrics for a single container
type ContainerMetrics struct {
	Name          string
	CPU           string
	Memory        string
	CPULimit      string
	MemoryLimit   string
	CPUPercent    float64
	MemoryPercent float64
}

// View types - use constants instead of magic strings for type safety
type viewMode string

const (
	viewList     viewMode = "list"
	viewLogs     viewMode = "logs"
	viewDetails  viewMode = "details"
	viewNetwork  viewMode = "network"
	viewEvents   viewMode = "events"
	viewMetrics  viewMode = "metrics"
	viewServices viewMode = "services"
	viewHelp     viewMode = "help"
)

// model holds the application state
// This is the single source of truth for what's currently displayed
type model struct {
	pods              []PodInfo                   // Current list of pods from K8s
	cursor            int                         // Index of currently selected pod
	view              viewMode                    // Current view mode (list/logs/details/network/events/metrics)
	err               error                       // Last error encountered (displayed in UI)
	loading           bool                        // Whether we're currently fetching data
	clientset         *kubernetes.Clientset       // K8s API client
	metricsClient     *metricsclientset.Clientset // Metrics API client
	selectedPod       *corev1.Pod                 // Full pod details for detail view (nil if not viewing details)
	logs              []string                    // Log lines for logs view
	logsLoading       bool                        // Whether we're currently fetching logs
	logsFollow        bool                        // Whether logs are in follow mode
	selectedContainer string                      // Selected container for logs view
	containerList     []string                    // List of containers in selected pod
	flows             []FlowInfo                  // Network flows for network view
	flowsLoading      bool                        // Whether we're currently fetching flows
	events            []EventInfo                 // Events for events view
	eventsLoading     bool                        // Whether we're currently fetching events
	metrics           *MetricsInfo                // Metrics for metrics view
	metricsLoading    bool                        // Whether we're currently fetching metrics
}

// PodInfo represents a simplified pod for display in the TUI
// This is our "view model" - we extract just what we need from the K8s API
type PodInfo struct {
	Name      string // Pod name
	Namespace string // Namespace the pod belongs to
	Status    string // Pod phase (Running, Pending, Failed, etc.)
	Ready     string // Format: "ready/total" containers
	Restarts  int32  // Total restart count across all containers
	Age       string // Human-readable age (e.g., "2h", "5d")
}

// fetchPods queries the K8s API for pod information across all namespaces
func fetchPods(clientset *kubernetes.Clientset) ([]PodInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// List pods across all namespaces (empty string means all)
	pods, err := clientset.CoreV1().Pods("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to list pods: %w", err)
	}

	// Convert K8s pod objects to our simplified PodInfo structs
	podInfos := make([]PodInfo, 0, len(pods.Items))
	for _, pod := range pods.Items {
		podInfos = append(podInfos, convertToPodInfo(&pod))
	}

	return podInfos, nil
}

// fetchPodDetails fetches full details for a specific pod
func fetchPodDetails(clientset *kubernetes.Clientset, namespace, name string) (*corev1.Pod, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Get the specific pod
	pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get pod details: %w", err)
	}

	return pod, nil
}

// fetchEvents fetches Kubernetes events related to a specific pod
func fetchEvents(clientset *kubernetes.Clientset, namespace, name string) ([]EventInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// List events in the pod's namespace
	events, err := clientset.CoreV1().Events(namespace).List(ctx, metav1.ListOptions{
		FieldSelector: fmt.Sprintf("involvedObject.name=%s", name),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to list events: %w", err)
	}

	// Convert to EventInfo
	eventInfos := make([]EventInfo, 0, len(events.Items))
	for _, event := range events.Items {
		eventInfos = append(eventInfos, EventInfo{
			Time:    event.LastTimestamp.Time.Format("2006-01-02 15:04:05"),
			Type:    event.Type,
			Reason:  event.Reason,
			Object:  fmt.Sprintf("%s/%s", event.InvolvedObject.Kind, event.InvolvedObject.Name),
			Message: event.Message,
		})
	}

	// Sort by time (most recent last, so we can show latest at bottom)
	// Events are usually already sorted, but let's ensure it
	return eventInfos, nil
}

// fetchMetrics fetches resource usage metrics for a specific pod
func fetchMetrics(clientset *kubernetes.Clientset, metricsClient *metricsclientset.Clientset, namespace, name string) (*MetricsInfo, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Get pod details for limits/requests
	pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get pod: %w", err)
	}

	// Get metrics from metrics server
	podMetrics, err := metricsClient.MetricsV1beta1().PodMetricses(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, fmt.Errorf("failed to get metrics (is metrics-server installed?): %w", err)
	}

	metrics := &MetricsInfo{
		PodName:   name,
		Namespace: namespace,
	}

	// Calculate totals and per-container metrics
	var totalCPU, totalMemory int64
	var totalCPULimit, totalMemoryLimit int64

	for _, containerMetrics := range podMetrics.Containers {
		// Find corresponding container spec
		var containerSpec *corev1.Container
		for i := range pod.Spec.Containers {
			if pod.Spec.Containers[i].Name == containerMetrics.Name {
				containerSpec = &pod.Spec.Containers[i]
				break
			}
		}

		cpu := containerMetrics.Usage.Cpu().MilliValue()
		memory := containerMetrics.Usage.Memory().Value()

		totalCPU += cpu
		totalMemory += memory

		cm := ContainerMetrics{
			Name:   containerMetrics.Name,
			CPU:    formatCPU(cpu),
			Memory: formatMemory(memory),
		}

		if containerSpec != nil {
			if limit := containerSpec.Resources.Limits.Cpu(); limit != nil {
				cpuLimit := limit.MilliValue()
				totalCPULimit += cpuLimit
				cm.CPULimit = formatCPU(cpuLimit)
				if cpuLimit > 0 {
					cm.CPUPercent = float64(cpu) / float64(cpuLimit) * 100
				}
			}
			if limit := containerSpec.Resources.Limits.Memory(); limit != nil {
				memLimit := limit.Value()
				totalMemoryLimit += memLimit
				cm.MemoryLimit = formatMemory(memLimit)
				if memLimit > 0 {
					cm.MemoryPercent = float64(memory) / float64(memLimit) * 100
				}
			}
		}

		metrics.Containers = append(metrics.Containers, cm)
	}

	metrics.TotalCPU = formatCPU(totalCPU)
	metrics.TotalMemory = formatMemory(totalMemory)

	if totalCPULimit > 0 {
		metrics.CPULimit = formatCPU(totalCPULimit)
		metrics.CPUPercent = float64(totalCPU) / float64(totalCPULimit) * 100
	}
	if totalMemoryLimit > 0 {
		metrics.MemoryLimit = formatMemory(totalMemoryLimit)
		metrics.MemoryPercent = float64(totalMemory) / float64(totalMemoryLimit) * 100
	}

	return metrics, nil
}

// formatCPU formats CPU in millicores
func formatCPU(milliCores int64) string {
	if milliCores >= 1000 {
		return fmt.Sprintf("%.2f", float64(milliCores)/1000.0)
	}
	return fmt.Sprintf("%dm", milliCores)
}

// formatMemory formats memory in human-readable units
func formatMemory(bytes int64) string {
	const (
		KB = 1024
		MB = 1024 * KB
		GB = 1024 * MB
	)

	if bytes >= GB {
		return fmt.Sprintf("%.2fGi", float64(bytes)/float64(GB))
	} else if bytes >= MB {
		return fmt.Sprintf("%.2fMi", float64(bytes)/float64(MB))
	} else if bytes >= KB {
		return fmt.Sprintf("%.2fKi", float64(bytes)/float64(KB))
	}
	return fmt.Sprintf("%dB", bytes)
}

// fetchLogs fetches the last N lines of logs for a specific pod and container
func fetchLogs(clientset *kubernetes.Clientset, namespace, name, containerName string, follow bool, tailLines int) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Configure log options
	tail := int64(tailLines)
	logOptions := &corev1.PodLogOptions{
		Container: containerName,
		TailLines: &tail,
		Follow:    follow,
	}

	// Get log stream
	req := clientset.CoreV1().Pods(namespace).GetLogs(name, logOptions)
	stream, err := req.Stream(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get logs from container '%s': %w", containerName, err)
	}
	defer stream.Close()

	// Read all logs
	var logs []string
	scanner := bufio.NewScanner(stream)
	for scanner.Scan() {
		logs = append(logs, scanner.Text())
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("error reading logs: %w", err)
	}

	return logs, nil
}

// getContainerNames gets list of container names for a pod
func getContainerNames(clientset *kubernetes.Clientset, namespace, name string) ([]string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	pod, err := clientset.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return nil, err
	}

	var containers []string
	for _, c := range pod.Spec.Containers {
		containers = append(containers, c.Name)
	}
	return containers, nil
}

// fetchNetworkFlows fetches network flows for a specific pod from Hubble
func fetchNetworkFlows(podNamespace, podName string) ([]FlowInfo, error) {
	// Connect to Hubble relay (assuming port-forward is running on localhost:4245)
	conn, err := grpc.NewClient("localhost:4245",
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Hubble: %w", err)
	}
	defer conn.Close()

	client := observerpb.NewObserverClient(conn)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// Create filter for the specific pod
	req := &observerpb.GetFlowsRequest{
		Number: 50, // Get last 50 flows
		Follow: false,
	}

	// Get flows
	stream, err := client.GetFlows(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("failed to get flows: %w", err)
	}

	var flows []FlowInfo
	for {
		resp, err := stream.Recv()
		if err != nil {
			break // End of stream or error
		}

		flow := resp.GetFlow()
		if flow == nil {
			continue
		}

		// Filter flows related to our pod
		sourcePod := flow.GetSource().GetPodName()
		destPod := flow.GetDestination().GetPodName()
		sourceNs := flow.GetSource().GetNamespace()
		destNs := flow.GetDestination().GetNamespace()

		// Only include flows where our pod is source or destination
		if (sourcePod == podName && sourceNs == podNamespace) ||
			(destPod == podName && destNs == podNamespace) {

			// Determine traffic direction
			trafficDir := "→"
			if destPod == podName && destNs == podNamespace {
				trafficDir = "←"
			}

			// Extract IP addresses
			sourceIP := flow.GetIP().GetSource()
			destIP := flow.GetIP().GetDestination()

			// Extract ports
			var sourcePort, destPort uint32
			if flow.GetL4() != nil {
				if tcp := flow.GetL4().GetTCP(); tcp != nil {
					sourcePort = tcp.GetSourcePort()
					destPort = tcp.GetDestinationPort()
				} else if udp := flow.GetL4().GetUDP(); udp != nil {
					sourcePort = udp.GetSourcePort()
					destPort = udp.GetDestinationPort()
				}
			}

			// Extract L7 information if available
			summary := flow.GetSummary()
			if flow.GetL7() != nil {
				l7 := flow.GetL7()
				if http := l7.GetHttp(); http != nil {
					// Extract HTTP details
					method := http.GetMethod()
					url := http.GetUrl()
					code := http.GetCode()
					if method != "" && url != "" {
						summary = fmt.Sprintf("HTTP %s %s", method, url)
					}
					if code != 0 {
						summary += fmt.Sprintf(" → %d", code)
					}
				}
			}

			flowInfo := FlowInfo{
				Time:        flow.GetTime().AsTime().Format("15:04:05"),
				Source:      formatEndpoint(flow.GetSource()),
				SourceIP:    sourceIP,
				SourcePort:  sourcePort,
				Destination: formatEndpoint(flow.GetDestination()),
				DestIP:      destIP,
				DestPort:    destPort,
				Protocol:    getProtocol(flow),
				Verdict:     flow.GetVerdict().String(),
				Summary:     summary,
				TCPFlags:    getTCPFlags(flow),
				TrafficDir:  trafficDir,
			}
			flows = append(flows, flowInfo)
		}
	}

	return flows, nil
}

// formatEndpoint formats a flow endpoint for display
func formatEndpoint(ep *observerpb.Endpoint) string {
	if ep == nil {
		return "unknown"
	}

	if ep.GetPodName() != "" {
		return fmt.Sprintf("%s/%s", ep.GetNamespace(), ep.GetPodName())
	}

	if ep.GetIdentity() != 0 {
		return fmt.Sprintf("ID:%d", ep.GetIdentity())
	}

	return "unknown"
}

// getProtocol extracts protocol information from a flow
func getProtocol(flow *observerpb.Flow) string {
	if flow.GetL4() != nil {
		if tcp := flow.GetL4().GetTCP(); tcp != nil {
			return "TCP"
		}
		if udp := flow.GetL4().GetUDP(); udp != nil {
			return "UDP"
		}
		if icmp := flow.GetL4().GetICMPv4(); icmp != nil {
			return "ICMPv4"
		}
		if icmp := flow.GetL4().GetICMPv6(); icmp != nil {
			return "ICMPv6"
		}
	}
	return "Unknown"
}

// getTCPFlags extracts TCP flags from a flow
func getTCPFlags(flow *observerpb.Flow) string {
	if flow.GetL4() == nil {
		return ""
	}

	tcp := flow.GetL4().GetTCP()
	if tcp == nil {
		return ""
	}

	flags := tcp.GetFlags()
	if flags == nil {
		return ""
	}

	var flagStrs []string
	if flags.GetSYN() {
		flagStrs = append(flagStrs, "SYN")
	}
	if flags.GetACK() {
		flagStrs = append(flagStrs, "ACK")
	}
	if flags.GetFIN() {
		flagStrs = append(flagStrs, "FIN")
	}
	if flags.GetRST() {
		flagStrs = append(flagStrs, "RST")
	}
	if flags.GetPSH() {
		flagStrs = append(flagStrs, "PSH")
	}
	if flags.GetURG() {
		flagStrs = append(flagStrs, "URG")
	}

	if len(flagStrs) == 0 {
		return ""
	}

	return fmt.Sprintf("[%s]", strings.Join(flagStrs, ","))
}

// convertToPodInfo extracts relevant information from a K8s pod
func convertToPodInfo(pod *corev1.Pod) PodInfo {
	return PodInfo{
		Name:      pod.Name,
		Namespace: pod.Namespace,
		Status:    string(pod.Status.Phase),
		Ready:     calculateReadyStatus(pod),
		Restarts:  calculateRestarts(pod),
		Age:       formatDuration(time.Since(pod.CreationTimestamp.Time)),
	}
}

// calculateReadyStatus returns the ready containers ratio (e.g., "1/1" or "0/2")
func calculateReadyStatus(pod *corev1.Pod) string {
	readyContainers := 0
	totalContainers := len(pod.Spec.Containers)

	for _, status := range pod.Status.ContainerStatuses {
		if status.Ready {
			readyContainers++
		}
	}

	return fmt.Sprintf("%d/%d", readyContainers, totalContainers)
}

// calculateRestarts returns the total restart count across all containers
func calculateRestarts(pod *corev1.Pod) int32 {
	var total int32
	for _, status := range pod.Status.ContainerStatuses {
		total += status.RestartCount
	}
	return total
}

// formatDuration formats a duration into a human-readable string
func formatDuration(d time.Duration) string {
	if d < time.Minute {
		return fmt.Sprintf("%ds", int(d.Seconds()))
	} else if d < time.Hour {
		return fmt.Sprintf("%dm", int(d.Minutes()))
	} else if d < 24*time.Hour {
		return fmt.Sprintf("%dh", int(d.Hours()))
	} else {
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

// initK8sClient creates a Kubernetes clientset
// It tries in-cluster config first (if running in a pod), then falls back to kubeconfig
func initK8sClient() (*kubernetes.Clientset, error) {
	// First, try in-cluster config (if we're running inside a K8s pod)
	config, err := rest.InClusterConfig()
	if err != nil {
		// Not in cluster, try kubeconfig file
		config, err = loadKubeconfig()
		if err != nil {
			return nil, fmt.Errorf("failed to load kubeconfig: %w", err)
		}
	}

	// Create the clientset
	clientset, err := kubernetes.NewForConfig(config)
	if err != nil {
		return nil, fmt.Errorf("failed to create kubernetes client: %w", err)
	}

	return clientset, nil
}

// loadKubeconfig loads the kubeconfig from standard locations
func loadKubeconfig() (*rest.Config, error) {
	// Try to find kubeconfig file
	var kubeconfig string
	if home := homedir.HomeDir(); home != "" {
		kubeconfig = filepath.Join(home, ".kube", "config")
	}

	// Build config from kubeconfig file
	config, err := clientcmd.BuildConfigFromFlags("", kubeconfig)
	if err != nil {
		return nil, err
	}

	return config, nil
}

// Init is called once at startup
func (m model) Init() tea.Cmd {
	return tea.Batch(
		fetchPodsCmd(m.clientset),
		tickCmd(),
	)
}

// Update handles all incoming messages (events) and returns updated state
// This is the heart of the application - all logic flows through here
func (m model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {

	case tea.KeyMsg:
		return m.handleKeyPress(msg)

	case podsFetchedMsg:
		return m.handlePodsFetched(msg)

	case podDetailsFetchedMsg:
		return m.handlePodDetailsFetched(msg)

	case logsFetchedMsg:
		return m.handleLogsFetched(msg)

	case flowsFetchedMsg:
		return m.handleFlowsFetched(msg)

	case eventsFetchedMsg:
		return m.handleEventsFetched(msg)

	case metricsFetchedMsg:
		return m.handleMetricsFetched(msg)

	case logsRefreshMsg:
		return m.handleLogsRefresh(msg)

	case refreshTickMsg:
		return m.handleRefreshTick()
	}

	return m, nil
}

// handleKeyPress processes keyboard input
func (m model) handleKeyPress(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	keyStr := msg.String()
	debugLog.Printf("KEY PRESSED: '%s' | Current view: %s | Cursor: %d | Pods: %d", keyStr, m.view, m.cursor, len(m.pods))

	// Handle view-specific key bindings first
	switch m.view {
	case viewDetails:
		debugLog.Printf("In details view, handling key: %s", keyStr)
		// In detail view, escape or q goes back to list
		if keyStr == "esc" || keyStr == "q" {
			debugLog.Printf("Switching back to list view")
			m.view = viewList
			m.selectedPod = nil
			return m, nil
		}
		// Allow 'l' to switch to logs from details view
		if keyStr == "l" {
			debugLog.Printf("Switching from details to logs view")
			if len(m.pods) > 0 && m.cursor < len(m.pods) {
				selected := m.pods[m.cursor]
				debugLog.Printf("Fetching logs for pod: %s/%s", selected.Namespace, selected.Name)
				m.logsLoading = true
				m.logs = nil
				m.err = nil
				m.view = viewLogs
				return m, fetchLogsCmd(m.clientset, selected.Namespace, selected.Name, "", false)
			}
		}
		// Allow 'n' to switch to network flows from details view
		if keyStr == "n" {
			debugLog.Printf("Switching from details to network view")
			if len(m.pods) > 0 && m.cursor < len(m.pods) {
				selected := m.pods[m.cursor]
				debugLog.Printf("Fetching flows for pod: %s/%s", selected.Namespace, selected.Name)
				m.flowsLoading = true
				m.flows = nil
				m.err = nil
				m.view = viewNetwork
				return m, fetchFlowsCmd(selected.Namespace, selected.Name)
			}
		}
		// Allow 'e' to switch to events from details view
		if keyStr == "e" {
			debugLog.Printf("Switching from details to events view")
			if len(m.pods) > 0 && m.cursor < len(m.pods) {
				selected := m.pods[m.cursor]
				debugLog.Printf("Fetching events for pod: %s/%s", selected.Namespace, selected.Name)
				m.eventsLoading = true
				m.events = nil
				m.err = nil
				m.view = viewEvents
				return m, fetchEventsCmd(m.clientset, selected.Namespace, selected.Name)
			}
		}
		// Allow 'u'/'m' to switch to metrics from details view
		if keyStr == "u" || keyStr == "m" {
			debugLog.Printf("Switching from details to metrics view")
			if len(m.pods) > 0 && m.cursor < len(m.pods) {
				selected := m.pods[m.cursor]
				debugLog.Printf("Fetching metrics for pod: %s/%s", selected.Namespace, selected.Name)
				m.metricsLoading = true
				m.metrics = nil
				m.err = nil
				m.view = viewMetrics
				return m, fetchMetricsCmd(m.clientset, m.metricsClient, selected.Namespace, selected.Name)
			}
		}
		if keyStr == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil

	case viewLogs:
		debugLog.Printf("In logs view, handling key: %s", keyStr)
		// In logs view, escape or q goes back to list
		if keyStr == "esc" || keyStr == "q" {
			debugLog.Printf("Switching back to list view from logs")
			m.view = viewList
			m.logs = nil
			m.logsLoading = false
			m.containerList = nil
			m.selectedContainer = ""
			return m, nil
		}
		// Switch between containers with tab or c
		if (keyStr == "tab" || keyStr == "c") && len(m.containerList) > 1 {
			// Find current container index and switch to next
			currentIdx := 0
			for i, c := range m.containerList {
				if c == m.selectedContainer {
					currentIdx = i
					break
				}
			}
			nextIdx := (currentIdx + 1) % len(m.containerList)
			nextContainer := m.containerList[nextIdx]

			debugLog.Printf("Switching to container: %s", nextContainer)
			if len(m.pods) > 0 && m.cursor < len(m.pods) {
				selected := m.pods[m.cursor]
				m.logsLoading = true
				m.selectedContainer = nextContainer
				return m, fetchLogsCmd(m.clientset, selected.Namespace, selected.Name, nextContainer, false)
			}
		}
		// Refresh logs with 'r'
		if keyStr == "r" {
			debugLog.Printf("Refreshing logs")
			if len(m.pods) > 0 && m.cursor < len(m.pods) {
				selected := m.pods[m.cursor]
				m.logsLoading = true
				return m, fetchLogsCmd(m.clientset, selected.Namespace, selected.Name, m.selectedContainer, false)
			}
		}
		// Toggle follow mode with 'f'
		if keyStr == "f" {
			debugLog.Printf("Toggling follow mode: %v -> %v", m.logsFollow, !m.logsFollow)
			m.logsFollow = !m.logsFollow
			if len(m.pods) > 0 && m.cursor < len(m.pods) {
				selected := m.pods[m.cursor]
				m.logsLoading = true
				if m.logsFollow {
					// Start follow mode - fetch logs and start ticker
					return m, tea.Batch(
						fetchLogsCmd(m.clientset, selected.Namespace, selected.Name, m.selectedContainer, false),
						logsTickCmd(),
					)
				} else {
					// Stop follow mode - just fetch logs once
					return m, fetchLogsCmd(m.clientset, selected.Namespace, selected.Name, m.selectedContainer, false)
				}
			}
		}
		if keyStr == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil

	case viewNetwork:
		debugLog.Printf("In network view, handling key: %s", keyStr)
		// In network view, escape or q goes back to list
		if keyStr == "esc" || keyStr == "q" {
			debugLog.Printf("Switching back to list view from network")
			m.view = viewList
			m.flows = nil
			m.flowsLoading = false
			return m, nil
		}
		if keyStr == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil

	case viewEvents:
		debugLog.Printf("In events view, handling key: %s", keyStr)
		// In events view, escape or q goes back to list
		if keyStr == "esc" || keyStr == "q" {
			debugLog.Printf("Switching back to list view from events")
			m.view = viewList
			m.events = nil
			m.eventsLoading = false
			return m, nil
		}
		if keyStr == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil

	case viewMetrics:
		debugLog.Printf("In metrics view, handling key: %s", keyStr)
		// In metrics view, escape or q goes back to list
		if keyStr == "esc" || keyStr == "q" {
			debugLog.Printf("Switching back to list view from metrics")
			m.view = viewList
			m.metrics = nil
			m.metricsLoading = false
			return m, nil
		}
		if keyStr == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil

	case viewHelp:
		debugLog.Printf("In help view, handling key: %s", keyStr)
		// In help view, any key goes back to list
		if keyStr == "esc" || keyStr == "q" || keyStr == "?" || keyStr == "h" {
			debugLog.Printf("Switching back to list view from help")
			m.view = viewList
			return m, nil
		}
		if keyStr == "ctrl+c" {
			return m, tea.Quit
		}
		return m, nil
	}

	// Handle list view key bindings
	debugLog.Printf("In list view, processing key: %s", keyStr)
	switch msg.String() {

	case "ctrl+c", "q":
		return m, tea.Quit

	case "up", "k":
		if m.cursor > 0 {
			m.cursor--
		}

	case "down", "j":
		if m.cursor < len(m.pods)-1 {
			m.cursor++
		}

	case "r":
		// Manual refresh
		debugLog.Printf("Manual refresh triggered")
		m.loading = true
		return m, fetchPodsCmd(m.clientset)

	case "enter":
		// Fetch full details for selected pod and switch to details view
		debugLog.Printf("Enter pressed, fetching pod details")
		if len(m.pods) > 0 && m.cursor < len(m.pods) {
			selected := m.pods[m.cursor]
			debugLog.Printf("Selected pod: %s/%s", selected.Namespace, selected.Name)
			return m, fetchPodDetailsCmd(m.clientset, selected.Namespace, selected.Name)
		}

	case "l":
		// Fetch logs for selected pod and switch to logs view
		debugLog.Printf("'l' key pressed - attempting to fetch logs")
		if len(m.pods) > 0 && m.cursor < len(m.pods) {
			selected := m.pods[m.cursor]
			debugLog.Printf("Fetching logs for pod: %s/%s", selected.Namespace, selected.Name)
			m.logsLoading = true
			m.logs = nil      // Clear previous logs
			m.err = nil       // Clear previous errors
			m.view = viewLogs // Switch to logs view immediately
			debugLog.Printf("View switched to: %s", m.view)
			return m, fetchLogsCmd(m.clientset, selected.Namespace, selected.Name, "", false)
		} else {
			// Show error if no pods available
			debugLog.Printf("Cannot fetch logs: pods=%d, cursor=%d", len(m.pods), m.cursor)
			m.err = fmt.Errorf("no pod selected or pods list is empty")
		}

	case "n":
		// Fetch network flows for selected pod and switch to network view
		debugLog.Printf("'n' key pressed - attempting to fetch network flows")
		if len(m.pods) > 0 && m.cursor < len(m.pods) {
			selected := m.pods[m.cursor]
			debugLog.Printf("Fetching network flows for pod: %s/%s", selected.Namespace, selected.Name)
			m.flowsLoading = true
			m.flows = nil
			m.err = nil
			m.view = viewNetwork
			return m, fetchFlowsCmd(selected.Namespace, selected.Name)
		} else {
			debugLog.Printf("Cannot fetch flows: pods=%d, cursor=%d", len(m.pods), m.cursor)
			m.err = fmt.Errorf("no pod selected or pods list is empty")
		}

	case "e":
		// Fetch events for selected pod and switch to events view
		debugLog.Printf("'e' key pressed - attempting to fetch events")
		if len(m.pods) > 0 && m.cursor < len(m.pods) {
			selected := m.pods[m.cursor]
			debugLog.Printf("Fetching events for pod: %s/%s", selected.Namespace, selected.Name)
			m.eventsLoading = true
			m.events = nil
			m.err = nil
			m.view = viewEvents
			return m, fetchEventsCmd(m.clientset, selected.Namespace, selected.Name)
		} else {
			debugLog.Printf("Cannot fetch events: pods=%d, cursor=%d", len(m.pods), m.cursor)
			m.err = fmt.Errorf("no pod selected or pods list is empty")
		}

	case "u", "m":
		// Fetch metrics for selected pod and switch to metrics view
		debugLog.Printf("'u/m' key pressed - attempting to fetch metrics")
		if len(m.pods) > 0 && m.cursor < len(m.pods) {
			selected := m.pods[m.cursor]
			debugLog.Printf("Fetching metrics for pod: %s/%s", selected.Namespace, selected.Name)
			m.metricsLoading = true
			m.metrics = nil
			m.err = nil
			m.view = viewMetrics
			return m, fetchMetricsCmd(m.clientset, m.metricsClient, selected.Namespace, selected.Name)
		} else {
			debugLog.Printf("Cannot fetch metrics: pods=%d, cursor=%d", len(m.pods), m.cursor)
			m.err = fmt.Errorf("no pod selected or pods list is empty")
		}

	case "?", "h":
		// Show help screen
		debugLog.Printf("'?' key pressed - showing help")
		m.view = viewHelp
		return m, nil
	}

	return m, nil
}

// handlePodsFetched processes the result of fetching pods from K8s
func (m model) handlePodsFetched(msg podsFetchedMsg) (tea.Model, tea.Cmd) {
	m.loading = false

	if msg.err != nil {
		m.err = msg.err
	} else {
		m.pods = msg.pods
		m.err = nil

		// Ensure cursor is in bounds
		if m.cursor >= len(m.pods) && len(m.pods) > 0 {
			m.cursor = len(m.pods) - 1
		}
	}

	return m, nil
}

// handlePodDetailsFetched processes the result of fetching full pod details
func (m model) handlePodDetailsFetched(msg podDetailsFetchedMsg) (tea.Model, tea.Cmd) {
	if msg.err != nil {
		m.err = msg.err
		return m, nil
	}

	// Store the pod details and switch to details view
	m.selectedPod = msg.pod
	m.view = viewDetails
	m.err = nil

	return m, nil
}

// handleLogsFetched processes the result of fetching logs
func (m model) handleLogsFetched(msg logsFetchedMsg) (tea.Model, tea.Cmd) {
	debugLog.Printf("handleLogsFetched called: err=%v, logs count=%d, containers=%v", msg.err, len(msg.logs), msg.containers)
	m.logsLoading = false

	if msg.err != nil {
		debugLog.Printf("Error fetching logs: %v", msg.err)
		m.err = msg.err
		return m, nil
	}

	// Store the logs, containers, and switch to logs view
	m.logs = msg.logs
	m.containerList = msg.containers
	m.selectedContainer = msg.selectedContainer
	m.view = viewLogs
	m.err = nil
	debugLog.Printf("Logs stored successfully, view is now: %s, container: %s", m.view, m.selectedContainer)

	return m, nil
}

// handleFlowsFetched processes the result of fetching network flows
func (m model) handleFlowsFetched(msg flowsFetchedMsg) (tea.Model, tea.Cmd) {
	debugLog.Printf("handleFlowsFetched called: err=%v, flows count=%d", msg.err, len(msg.flows))
	m.flowsLoading = false

	if msg.err != nil {
		debugLog.Printf("Error fetching flows: %v", msg.err)
		m.err = msg.err
		return m, nil
	}

	// Store the flows and switch to network view
	m.flows = msg.flows
	m.view = viewNetwork
	m.err = nil
	debugLog.Printf("Flows stored successfully, view is now: %s", m.view)

	return m, nil
}

// handleEventsFetched processes the result of fetching events
func (m model) handleEventsFetched(msg eventsFetchedMsg) (tea.Model, tea.Cmd) {
	debugLog.Printf("handleEventsFetched called: err=%v, events count=%d", msg.err, len(msg.events))
	m.eventsLoading = false

	if msg.err != nil {
		debugLog.Printf("Error fetching events: %v", msg.err)
		m.err = msg.err
		return m, nil
	}

	// Store the events and switch to events view
	m.events = msg.events
	m.view = viewEvents
	m.err = nil
	debugLog.Printf("Events stored successfully, view is now: %s", m.view)

	return m, nil
}

// handleMetricsFetched processes the result of fetching metrics
func (m model) handleMetricsFetched(msg metricsFetchedMsg) (tea.Model, tea.Cmd) {
	debugLog.Printf("handleMetricsFetched called: err=%v", msg.err)
	m.metricsLoading = false

	if msg.err != nil {
		debugLog.Printf("Error fetching metrics: %v", msg.err)
		m.err = msg.err
		return m, nil
	}

	// Store the metrics and switch to metrics view
	m.metrics = msg.metrics
	m.view = viewMetrics
	m.err = nil
	debugLog.Printf("Metrics stored successfully, view is now: %s", m.view)

	return m, nil
}

// handleLogsRefresh refreshes logs in follow mode
func (m model) handleLogsRefresh(msg logsRefreshMsg) (tea.Model, tea.Cmd) {
	// Only refresh if still in logs view and follow mode is on
	if m.view == viewLogs && m.logsFollow && len(m.pods) > 0 && m.cursor < len(m.pods) {
		selected := m.pods[m.cursor]
		debugLog.Printf("Auto-refreshing logs in follow mode for %s/%s", selected.Namespace, selected.Name)
		return m, tea.Batch(
			fetchLogsCmd(m.clientset, selected.Namespace, selected.Name, m.selectedContainer, false),
			logsTickCmd(),
		)
	}
	return m, nil
}

// handleRefreshTick triggers an auto-refresh and schedules the next tick
func (m model) handleRefreshTick() (tea.Model, tea.Cmd) {
	// Only refresh pods if we're in list view
	if m.view == viewList {
		return m, tea.Batch(
			fetchPodsCmd(m.clientset),
			tickCmd(),
		)
	}
	// Still tick but don't refresh if in other views
	return m, tickCmd()
}

// View renders the UI based on current state
// This is called after every Update() to refresh the display
func (m model) View() string {
	// Show error state (but not if we're just in logs view - show it inline there)
	if m.err != nil && m.view != viewLogs {
		return m.renderError()
	}

	// Show loading state (only if we have no data yet)
	if m.loading && len(m.pods) == 0 {
		return m.renderLoading()
	}

	// Render based on current view mode
	switch m.view {
	case viewList:
		return m.renderListView()
	case viewDetails:
		return m.renderDetailsView()
	case viewLogs:
		debugLog.Printf("Rendering logs view: logsLoading=%v, logs count=%d, err=%v", m.logsLoading, len(m.logs), m.err)
		return m.renderLogsView()
	case viewNetwork:
		debugLog.Printf("Rendering network view: flowsLoading=%v, flows count=%d, err=%v", m.flowsLoading, len(m.flows), m.err)
		return m.renderNetworkView()
	case viewEvents:
		debugLog.Printf("Rendering events view: eventsLoading=%v, events count=%d, err=%v", m.eventsLoading, len(m.events), m.err)
		return m.renderEventsView()
	case viewMetrics:
		debugLog.Printf("Rendering metrics view: metricsLoading=%v, err=%v", m.metricsLoading, m.err)
		return m.renderMetricsView()
	case viewHelp:
		return m.renderHelpView()
	default:
		return "Unknown view"
	}
}

// renderError shows error state with helpful message
func (m model) renderError() string {
	var s string
	s += "🚀 K8s Debug TUI\n\n"
	s += fmt.Sprintf("❌ Error: %v\n\n", m.err)
	s += "Keys: r: retry | q: quit\n"
	return s
}

// renderLoading shows a simple loading indicator
func (m model) renderLoading() string {
	var s string
	s += "🚀 K8s Debug TUI\n\n"
	s += "Loading pods...\n"
	return s
}

// renderListView shows the main pod list table
func (m model) renderListView() string {
	var s string

	// Status bar
	s += "╔═══════════════════════════════════════════════════════════════════════╗\n"
	s += "║              🚀 K8s Debug TUI - Pod List View                        ║\n"
	s += "╚═══════════════════════════════════════════════════════════════════════╝\n\n"

	// Pod count and status
	runningCount := 0
	failedCount := 0
	pendingCount := 0
	for _, pod := range m.pods {
		switch pod.Status {
		case "Running":
			runningCount++
		case "Failed", "CrashLoopBackOff", "Error":
			failedCount++
		case "Pending":
			pendingCount++
		}
	}

	s += fmt.Sprintf("📊 Total: %d pods | ", len(m.pods))
	if runningCount > 0 {
		s += fmt.Sprintf("✅ Running: %d | ", runningCount)
	}
	if pendingCount > 0 {
		s += fmt.Sprintf("🟡 Pending: %d | ", pendingCount)
	}
	if failedCount > 0 {
		s += fmt.Sprintf("❌ Failed: %d | ", failedCount)
	}
	s += fmt.Sprintf("▶ Selected: %d\n\n", m.cursor+1)

	// Render table
	s += m.renderPodTable()

	// Show help text
	s += "\n\n"
	s += "Keys: ↑/k: up | ↓/j: down | r: refresh | enter: details | l: logs | e: events | u: metrics | n: network | ?: help | q: quit\n"

	return s
}

// renderPodTable renders the table of pods
func (m model) renderPodTable() string {
	var s string

	// Table header
	s += fmt.Sprintf("%-40s %-20s %-22s %-10s %-12s %-8s\n",
		"NAME", "NAMESPACE", "STATUS", "READY", "RESTARTS", "AGE")
	s += "────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────────\n"

	// Table rows
	for i, pod := range m.pods {
		s += m.renderPodRow(i, pod)
	}

	return s
}

// renderPodRow renders a single pod table row
func (m model) renderPodRow(index int, pod PodInfo) string {
	// Show cursor for selected pod
	cursor := " "
	if m.cursor == index {
		cursor = "▶"
	}

	// Truncate name if too long
	name := pod.Name
	if len(name) > 38 {
		name = name[:35] + "..."
	}

	// Color-code status with ANSI colors + emojis
	status := pod.Status
	const (
		colorReset  = "\033[0m"
		colorGreen  = "\033[32m"
		colorYellow = "\033[33m"
		colorRed    = "\033[31m"
		colorBlue   = "\033[34m"
		colorGray   = "\033[90m"
	)

	switch status {
	case "Running":
		if pod.Ready == "0/1" || pod.Ready == "0/2" {
			status = colorYellow + "⚠️  " + status + colorReset // Warning if running but not ready
		} else {
			status = colorGreen + "✅ " + status + colorReset // Green for running and ready
		}
	case "Pending":
		status = colorYellow + "🟡 " + status + colorReset
	case "Failed", "CrashLoopBackOff", "Error":
		status = colorRed + "❌ " + status + colorReset
	case "Succeeded":
		status = colorGreen + "✅ " + status + colorReset
	case "Terminating":
		status = colorBlue + "🔄 " + status + colorReset
	default:
		status = colorGray + "❓ " + status + colorReset
	}

	// Highlight high restart count
	restarts := fmt.Sprintf("%d", pod.Restarts)
	if pod.Restarts > 5 {
		restarts = "⚠️ " + restarts
	} else if pod.Restarts > 0 {
		restarts = "⚡ " + restarts
	}

	return fmt.Sprintf("%s %-38s %-20s %-22s %-10s %-12s %-8s\n",
		cursor, name, pod.Namespace, status, pod.Ready, restarts, pod.Age)
}

// renderDetailsView shows detailed information about the selected pod
func (m model) renderDetailsView() string {
	if m.selectedPod == nil {
		return "No pod selected\n\nPress 'esc' to go back"
	}

	pod := m.selectedPod
	var s string

	// Header
	s += fmt.Sprintf("🔍 Pod Details: %s\n", pod.Name)
	s += "═══════════════════════════════════════════════════════════════════════\n\n"

	// Basic Info
	s += "📋 Basic Information:\n"
	s += fmt.Sprintf("  Name:       %s\n", pod.Name)
	s += fmt.Sprintf("  Namespace:  %s\n", pod.Namespace)
	s += fmt.Sprintf("  Status:     %s\n", pod.Status.Phase)
	s += fmt.Sprintf("  Node:       %s\n", pod.Spec.NodeName)
	s += fmt.Sprintf("  IP:         %s\n", pod.Status.PodIP)
	s += fmt.Sprintf("  Created:    %s\n", pod.CreationTimestamp.Format(time.RFC3339))
	s += "\n"

	// Labels
	if len(pod.Labels) > 0 {
		s += "🏷️  Labels:\n"
		for key, value := range pod.Labels {
			s += fmt.Sprintf("  %s: %s\n", key, value)
		}
		s += "\n"
	}

	// Annotations (limit to first 3 for readability)
	if len(pod.Annotations) > 0 {
		s += "📝 Annotations:\n"
		count := 0
		for key, value := range pod.Annotations {
			if count >= 3 {
				s += fmt.Sprintf("  ... and %d more\n", len(pod.Annotations)-3)
				break
			}
			// Truncate long values
			if len(value) > 60 {
				value = value[:57] + "..."
			}
			s += fmt.Sprintf("  %s: %s\n", key, value)
			count++
		}
		s += "\n"
	}

	// Conditions
	if len(pod.Status.Conditions) > 0 {
		s += "✅ Conditions:\n"
		for _, cond := range pod.Status.Conditions {
			status := "❌"
			if cond.Status == corev1.ConditionTrue {
				status = "✅"
			}
			s += fmt.Sprintf("  %s %s (Reason: %s)\n", status, cond.Type, cond.Reason)
		}
		s += "\n"
	}

	// Containers
	s += "📦 Containers:\n"
	for _, container := range pod.Spec.Containers {
		s += fmt.Sprintf("  • %s\n", container.Name)
		s += fmt.Sprintf("    Image: %s\n", container.Image)

		// Find container status
		for _, status := range pod.Status.ContainerStatuses {
			if status.Name == container.Name {
				if status.Ready {
					s += "    Status: ✅ Ready\n"
				} else {
					s += "    Status: ❌ Not Ready\n"
				}
				s += fmt.Sprintf("    Restarts: %d\n", status.RestartCount)

				// Show container state
				if status.State.Running != nil {
					s += fmt.Sprintf("    Running since: %s\n",
						status.State.Running.StartedAt.Format(time.RFC3339))
				} else if status.State.Waiting != nil {
					s += fmt.Sprintf("    Waiting: %s (%s)\n",
						status.State.Waiting.Reason, status.State.Waiting.Message)
				} else if status.State.Terminated != nil {
					s += fmt.Sprintf("    Terminated: %s (%s)\n",
						status.State.Terminated.Reason, status.State.Terminated.Message)
				}
				break
			}
		}
	}

	s += "\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "Keys: esc/q: back to list | ctrl+c: quit\n"

	return s
}

// renderLogsView shows the logs for the selected pod
func (m model) renderLogsView() string {
	var s string

	s += "\n\n" // Add some spacing at the top

	// Get pod name from current selection
	var podName, podNamespace string
	if len(m.pods) > 0 && m.cursor < len(m.pods) {
		podName = m.pods[m.cursor].Name
		podNamespace = m.pods[m.cursor].Namespace
	}

	// Show loading state
	if m.logsLoading {
		s += "═══════════════════════════════════════════════════════════════════════\n"
		s += fmt.Sprintf("📝 LOGS VIEW - Loading logs for: %s/%s\n", podNamespace, podName)
		s += "═══════════════════════════════════════════════════════════════════════\n\n"
		s += "Please wait...\n\n"
		s += "Keys: esc/q: back to list\n"
		return s
	}

	// Header
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += fmt.Sprintf("📝 LOGS VIEW: %s/%s", podNamespace, podName)

	// Show follow mode indicator
	if m.logsFollow {
		s += " 🔴 [FOLLOW MODE]"
	}
	s += "\n"

	// Show container info if multiple containers
	if len(m.containerList) > 0 {
		s += fmt.Sprintf("Container: [%s]", m.selectedContainer)
		if len(m.containerList) > 1 {
			s += fmt.Sprintf(" - %d containers (Tab to switch)", len(m.containerList))
		}
		s += "\n"
	}
	s += "═══════════════════════════════════════════════════════════════════════\n\n"

	// Show error if any
	if m.err != nil {
		s += fmt.Sprintf("❌ Error: %v\n\n", m.err)
		s += "Try selecting a different pod or check that the pod is running.\n\n"
	} else if len(m.logs) == 0 {
		// Show logs
		s += "⚠️  No logs available for this container.\n\n"
		s += "This could mean:\n"
		s += "  • The container just started and hasn't logged anything yet\n"
		s += "  • The container hasn't produced any output\n"
		s += "  • The container is not in Running state\n\n"
	} else {
		// Show the log count
		s += fmt.Sprintf("📊 Showing %d log lines (last 100)\n\n", len(m.logs))

		// Show last 25 lines (or all if less than 25)
		startIdx := 0
		if len(m.logs) > 25 {
			startIdx = len(m.logs) - 25
			s += fmt.Sprintf("... (%d more lines above) ...\n\n", startIdx)
		}

		for i := startIdx; i < len(m.logs); i++ {
			s += m.logs[i] + "\n"
		}
		s += "\n"
	}

	s += "═══════════════════════════════════════════════════════════════════════\n"
	helpText := "Keys: r: refresh | f: "
	if m.logsFollow {
		helpText += "stop follow"
	} else {
		helpText += "follow mode"
	}
	if len(m.containerList) > 1 {
		helpText += " | tab/c: switch container"
	}
	helpText += " | esc/q: back | ctrl+c: quit\n"
	s += helpText

	return s
}

// renderNetworkView shows the network flows for the selected pod
func (m model) renderNetworkView() string {
	var s string

	s += "\n\n" // Add some spacing at the top

	// Get pod name from current selection
	var podName, podNamespace string
	if len(m.pods) > 0 && m.cursor < len(m.pods) {
		podName = m.pods[m.cursor].Name
		podNamespace = m.pods[m.cursor].Namespace
	}

	// Show loading state
	if m.flowsLoading {
		s += "═══════════════════════════════════════════════════════════════════════\n"
		s += fmt.Sprintf("🌐 NETWORK VIEW - Loading flows for: %s/%s\n", podNamespace, podName)
		s += "═══════════════════════════════════════════════════════════════════════\n\n"
		s += "Please wait...\n\n"
		s += "Keys: esc/q: back to list\n"
		return s
	}

	// Header
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += fmt.Sprintf("🌐 NETWORK VIEW: %s/%s\n", podNamespace, podName)
	s += "═══════════════════════════════════════════════════════════════════════\n\n"

	// Show error if any
	if m.err != nil {
		s += fmt.Sprintf("❌ Error: %v\n\n", m.err)
		s += "Make sure Hubble is enabled and port-forward is running:\n"
		s += "  cilium hubble port-forward &\n\n"
	} else if len(m.flows) == 0 {
		s += "⚠️  No network flows found for this pod.\n\n"
		s += "This could mean:\n"
		s += "  • The pod hasn't generated any network traffic yet\n"
		s += "  • Hubble is not properly configured\n"
		s += "  • The pod is not managed by Cilium\n\n"
	} else {
		// Count flow types and directions
		forwardedCount := 0
		droppedCount := 0
		inboundCount := 0
		outboundCount := 0

		for _, flow := range m.flows {
			if flow.Verdict == "FORWARDED" {
				forwardedCount++
			} else if flow.Verdict == "DROPPED" {
				droppedCount++
			}
			if flow.TrafficDir == "→" {
				outboundCount++
			} else {
				inboundCount++
			}
		}

		// Show flow statistics
		s += fmt.Sprintf("📊 Flow Statistics:\n")
		s += fmt.Sprintf("   Total: %d flows (showing last 20)\n", len(m.flows))
		s += fmt.Sprintf("   Direction: %d → outbound | %d ← inbound\n", outboundCount, inboundCount)
		s += fmt.Sprintf("   Verdict: \033[32m%d ✅ forwarded\033[0m", forwardedCount)
		if droppedCount > 0 {
			s += fmt.Sprintf(" | \033[31m%d ❌ dropped\033[0m", droppedCount)
		}
		s += "\n\n"

		// More detailed view with IP addresses and ports
		// Show flows (last 20 for readability)
		startIdx := 0
		if len(m.flows) > 20 {
			startIdx = len(m.flows) - 20
		}

		for i := startIdx; i < len(m.flows); i++ {
			flow := m.flows[i]

			// Format source and destination with IPs and ports
			srcDisplay := flow.Source
			if flow.SourceIP != "" {
				srcDisplay = fmt.Sprintf("%s (%s", flow.Source, flow.SourceIP)
				if flow.SourcePort > 0 {
					srcDisplay += fmt.Sprintf(":%d", flow.SourcePort)
				}
				srcDisplay += ")"
			}

			destDisplay := flow.Destination
			if flow.DestIP != "" {
				destDisplay = fmt.Sprintf("%s (%s", flow.Destination, flow.DestIP)
				if flow.DestPort > 0 {
					destDisplay += fmt.Sprintf(":%d", flow.DestPort)
				}
				destDisplay += ")"
			}

			// ANSI color codes
			const (
				colorReset   = "\033[0m"
				colorGreen   = "\033[32m"
				colorRed     = "\033[31m"
				colorYellow  = "\033[33m"
				colorBlue    = "\033[34m"
				colorCyan    = "\033[36m"
				colorMagenta = "\033[35m"
				bgRed        = "\033[41m"
			)

			// Determine if this flow should be highlighted (DROPPED)
			isDropped := flow.Verdict == "DROPPED"

			// Flow header with time and direction (color by direction)
			dirColor := colorBlue
			if flow.TrafficDir == "←" {
				dirColor = colorCyan
			}
			s += fmt.Sprintf("\n[%s] %s%s%s %s\n", flow.Time, dirColor, flow.TrafficDir, colorReset, flow.Protocol)

			// Source and destination
			if isDropped {
				s += fmt.Sprintf("  %sFrom: %s%s\n", colorRed, srcDisplay, colorReset)
				s += fmt.Sprintf("  %sTo:   %s%s\n", colorRed, destDisplay, colorReset)
			} else {
				s += fmt.Sprintf("  From: %s\n", srcDisplay)
				s += fmt.Sprintf("  To:   %s\n", destDisplay)
			}

			// Verdict with color
			verdict := flow.Verdict
			if verdict == "FORWARDED" {
				verdict = colorGreen + "✅ " + verdict + colorReset
			} else if verdict == "DROPPED" {
				verdict = bgRed + " ❌ " + verdict + " " + colorReset
			} else if verdict == "ERROR" {
				verdict = colorYellow + "⚠️  " + verdict + colorReset
			}
			s += fmt.Sprintf("  Verdict: %s", verdict)

			// Add TCP flags if available (color-coded)
			if flow.TCPFlags != "" {
				flagColor := colorMagenta
				s += fmt.Sprintf(" | %sFlags: %s%s", flagColor, flow.TCPFlags, colorReset)
			}
			s += "\n"

			// Add summary if available - extract HTTP status codes
			if flow.Summary != "" && flow.Summary != "TCP Flags: SYN" {
				summary := flow.Summary
				// Check for HTTP status codes
				if strings.Contains(summary, "200") || strings.Contains(summary, "HTTP/1") {
					summary = colorGreen + summary + colorReset
				} else if strings.Contains(summary, "404") || strings.Contains(summary, "500") || strings.Contains(summary, "503") {
					summary = colorRed + summary + colorReset
				} else if strings.Contains(summary, "301") || strings.Contains(summary, "302") {
					summary = colorYellow + summary + colorReset
				}
				s += fmt.Sprintf("  Info: %s\n", summary)
			}

			// Draw separator (red if dropped)
			if isDropped {
				s += "  " + colorRed + strings.Repeat("═", 70) + colorReset + "\n"
			} else {
				s += "  " + strings.Repeat("─", 70) + "\n"
			}
		}
		s += "\n"
	}

	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "Keys: esc/q: back to list | ctrl+c: quit\n"
	s += "\nℹ️  Powered by Cilium Hubble - eBPF-based network observability\n"

	return s
}

// renderEventsView shows Kubernetes events for the selected pod
func (m model) renderEventsView() string {
	var s string

	s += "\n\n" // Add some spacing at the top

	// Get pod name from current selection
	var podName, podNamespace string
	if len(m.pods) > 0 && m.cursor < len(m.pods) {
		podName = m.pods[m.cursor].Name
		podNamespace = m.pods[m.cursor].Namespace
	}

	// Show loading state
	if m.eventsLoading {
		s += "═══════════════════════════════════════════════════════════════════════\n"
		s += fmt.Sprintf("📋 EVENTS VIEW - Loading events for: %s/%s\n", podNamespace, podName)
		s += "═══════════════════════════════════════════════════════════════════════\n\n"
		s += "Please wait...\n\n"
		s += "Keys: esc/q: back to list\n"
		return s
	}

	// Header
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += fmt.Sprintf("📋 EVENTS VIEW: %s/%s\n", podNamespace, podName)
	s += "═══════════════════════════════════════════════════════════════════════\n\n"

	// Show error if any
	if m.err != nil {
		s += fmt.Sprintf("❌ Error: %v\n\n", m.err)
		s += "Check that the pod exists and you have permissions.\n\n"
	} else if len(m.events) == 0 {
		s += "✅ No events found for this pod.\n\n"
		s += "This is good! It means:\n"
		s += "  • No errors or warnings have been recorded\n"
		s += "  • The pod is running smoothly\n"
		s += "  • No scheduling or startup issues\n\n"
	} else {
		// Show event count
		s += fmt.Sprintf("📊 Total events: %d\n\n", len(m.events))

		// Count event types
		normalCount := 0
		warningCount := 0
		for _, event := range m.events {
			if event.Type == "Normal" {
				normalCount++
			} else {
				warningCount++
			}
		}
		s += fmt.Sprintf("   ✅ Normal: %d  |  ⚠️  Warning: %d\n\n", normalCount, warningCount)

		// Table header
		s += fmt.Sprintf("%-20s %-10s %-25s %-50s\n",
			"TIME", "TYPE", "REASON", "MESSAGE")
		s += "────────────────────────────────────────────────────────────────────────────────────────────────────────────\n"

		// Show most recent 20 events
		startIdx := 0
		if len(m.events) > 20 {
			startIdx = len(m.events) - 20
			s += fmt.Sprintf("... (showing last 20 of %d events) ...\n\n", len(m.events))
		}

		for i := startIdx; i < len(m.events); i++ {
			event := m.events[i]

			// Truncate message if too long
			msg := event.Message
			if len(msg) > 48 {
				msg = msg[:45] + "..."
			}

			// Format type with icon
			eventType := event.Type
			if eventType == "Normal" {
				eventType = "✅ Normal"
			} else if eventType == "Warning" {
				eventType = "⚠️  Warning"
			}

			// Truncate reason if needed
			reason := event.Reason
			if len(reason) > 23 {
				reason = reason[:20] + "..."
			}

			s += fmt.Sprintf("%-20s %-10s %-25s %-50s\n",
				event.Time, eventType, reason, msg)
		}
		s += "\n"
	}

	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "Keys: esc/q: back to list | ctrl+c: quit\n"

	return s
}

// renderMetricsView shows resource usage metrics for the selected pod
func (m model) renderMetricsView() string {
	var s string

	s += "\n\n" // Add some spacing at the top

	// Get pod name from current selection
	var podName, podNamespace string
	if len(m.pods) > 0 && m.cursor < len(m.pods) {
		podName = m.pods[m.cursor].Name
		podNamespace = m.pods[m.cursor].Namespace
	}

	// Show loading state
	if m.metricsLoading {
		s += "═══════════════════════════════════════════════════════════════════════\n"
		s += fmt.Sprintf("📊 METRICS VIEW - Loading metrics for: %s/%s\n", podNamespace, podName)
		s += "═══════════════════════════════════════════════════════════════════════\n\n"
		s += "Please wait...\n\n"
		s += "Keys: esc/q: back to list\n"
		return s
	}

	// Header
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += fmt.Sprintf("📊 RESOURCE USAGE: %s/%s\n", podNamespace, podName)
	s += "═══════════════════════════════════════════════════════════════════════\n\n"

	// Show error if any
	if m.err != nil {
		s += fmt.Sprintf("❌ Error: %v\n\n", m.err)
		s += "Make sure metrics-server is installed:\n"
		s += "  kubectl apply -f https://github.com/kubernetes-sigs/metrics-server/releases/latest/download/components.yaml\n\n"
		s += "Or for minikube:\n"
		s += "  minikube addons enable metrics-server\n\n"
	} else if m.metrics == nil {
		s += "⚠️  No metrics available.\n\n"
	} else {
		// Pod-level metrics summary
		s += "📈 POD TOTALS:\n"
		s += "═══════════════════════════════════════════════════════════════════════\n"

		// CPU
		s += fmt.Sprintf("  CPU:    %s", m.metrics.TotalCPU)
		if m.metrics.CPULimit != "" {
			s += fmt.Sprintf(" / %s (%.1f%%)", m.metrics.CPULimit, m.metrics.CPUPercent)
			s += "  " + renderProgressBar(m.metrics.CPUPercent, 30)
		}
		s += "\n"

		// Memory
		s += fmt.Sprintf("  Memory: %s", m.metrics.TotalMemory)
		if m.metrics.MemoryLimit != "" {
			s += fmt.Sprintf(" / %s (%.1f%%)", m.metrics.MemoryLimit, m.metrics.MemoryPercent)
			s += "  " + renderProgressBar(m.metrics.MemoryPercent, 30)
		}
		s += "\n\n"

		// Container-level metrics
		if len(m.metrics.Containers) > 0 {
			s += "📦 CONTAINER METRICS:\n"
			s += "═══════════════════════════════════════════════════════════════════════\n\n"

			for _, container := range m.metrics.Containers {
				s += fmt.Sprintf("🔹 %s\n", container.Name)
				s += "───────────────────────────────────────────────────────────────────────\n"

				// CPU
				s += fmt.Sprintf("  CPU:    %s", container.CPU)
				if container.CPULimit != "" {
					s += fmt.Sprintf(" / %s (%.1f%%)", container.CPULimit, container.CPUPercent)
					s += "  " + renderProgressBar(container.CPUPercent, 25)
				} else {
					s += " (no limit)"
				}
				s += "\n"

				// Memory
				s += fmt.Sprintf("  Memory: %s", container.Memory)
				if container.MemoryLimit != "" {
					s += fmt.Sprintf(" / %s (%.1f%%)", container.MemoryLimit, container.MemoryPercent)
					s += "  " + renderProgressBar(container.MemoryPercent, 25)
				} else {
					s += " (no limit)"
				}
				s += "\n\n"
			}
		}

		// Resource recommendations
		s += "💡 RECOMMENDATIONS:\n"
		s += "═══════════════════════════════════════════════════════════════════════\n"

		hasRecommendation := false
		for _, container := range m.metrics.Containers {
			if container.CPUPercent > 80 && container.CPULimit != "" {
				s += fmt.Sprintf("  ⚠️  Container '%s' CPU usage is high (%.1f%%) - consider increasing limits\n", container.Name, container.CPUPercent)
				hasRecommendation = true
			}
			if container.MemoryPercent > 80 && container.MemoryLimit != "" {
				s += fmt.Sprintf("  ⚠️  Container '%s' Memory usage is high (%.1f%%) - risk of OOMKill\n", container.Name, container.MemoryPercent)
				hasRecommendation = true
			}
			if container.CPULimit == "" {
				s += fmt.Sprintf("  ℹ️  Container '%s' has no CPU limit set\n", container.Name)
				hasRecommendation = true
			}
			if container.MemoryLimit == "" {
				s += fmt.Sprintf("  ℹ️  Container '%s' has no Memory limit set\n", container.Name)
				hasRecommendation = true
			}
		}

		if !hasRecommendation {
			s += "  ✅ Resource usage looks healthy!\n"
		}
		s += "\n"
	}

	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "Keys: esc/q: back to list | ctrl+c: quit\n"

	return s
}

// renderProgressBar renders a simple progress bar
func renderProgressBar(percent float64, width int) string {
	if percent < 0 {
		percent = 0
	}
	if percent > 100 {
		percent = 100
	}

	filled := int(percent / 100 * float64(width))
	bar := "["
	for i := 0; i < width; i++ {
		if i < filled {
			if percent > 90 {
				bar += "🔴" // Red for critical
			} else if percent > 75 {
				bar += "🟡" // Yellow for warning
			} else {
				bar += "🟢" // Green for normal
			}
		} else {
			bar += "░"
		}
	}
	bar += "]"
	return bar
}

// renderHelpView shows the help screen with all keybindings
func (m model) renderHelpView() string {
	var s string

	s += "\n\n"
	s += "╔═══════════════════════════════════════════════════════════════════════╗\n"
	s += "║                   🚀 K8s Debug TUI - HELP SCREEN                     ║\n"
	s += "╚═══════════════════════════════════════════════════════════════════════╝\n\n"

	s += "📋 NAVIGATION (List View)\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  ↑ / k          Move cursor up\n"
	s += "  ↓ / j          Move cursor down\n"
	s += "  r              Refresh pod list\n"
	s += "  q              Quit application\n"
	s += "  ? / h          Show this help screen\n\n"

	s += "🔍 VIEW POD INFORMATION\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  Enter          View detailed pod information\n"
	s += "  l              View container logs\n"
	s += "  e              View Kubernetes events\n"
	s += "  u / m          View resource usage (CPU/Memory)\n"
	s += "  n              View network flows (Hubble/eBPF)\n\n"

	s += "📝 LOGS VIEW (when viewing logs)\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  r              Refresh logs\n"
	s += "  f              Toggle follow mode (real-time streaming)\n"
	s += "  Tab / c        Switch container (multi-container pods)\n"
	s += "  esc / q        Back to pod list\n\n"

	s += "🎨 COLOR CODING & SYMBOLS\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  Pod Status:\n"
	s += "    \033[32m✅ Running (Ready)\033[0m       \033[33m🟡 Pending\033[0m          \033[31m❌ Failed/Error\033[0m\n"
	s += "    \033[33m⚠️  Running (Not Ready)\033[0m  \033[34m🔄 Terminating\033[0m      \033[90m❓ Unknown\033[0m\n"
	s += "  Restarts:\n"
	s += "    ⚡ 1-5 restarts          ⚠️  >5 restarts (warning!)\n"
	s += "  Network Flows:\n"
	s += "    \033[32m✅ FORWARDED\033[0m (allowed)   \033[31m❌ DROPPED\033[0m (blocked)    \033[33m⚠️  ERROR\033[0m\n"
	s += "    \033[34m→\033[0m Outbound               \033[36m←\033[0m Inbound\n\n"

	s += "📊 FEATURES\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  ✅ Real-time Updates      - Auto-refresh every 3 seconds\n"
	s += "  ✅ Multi-Container        - Switch between containers in pods\n"
	s += "  ✅ Follow Mode            - Live log streaming\n"
	s += "  ✅ eBPF Network Flows     - Powered by Cilium Hubble\n"
	s += "  ✅ Resource Monitoring    - CPU & Memory with smart alerts\n"
	s += "  ✅ Event Tracking         - All K8s events for debugging\n"
	s += "  ✅ HTTP Inspection        - L7 visibility with status codes\n"
	s += "  ✅ TCP State Tracking     - See SYN/ACK/FIN handshakes\n\n"

	s += "🌐 NETWORK VIEW (Hubble) - ✨ ENHANCED!\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  Shows eBPF-powered network flows with:\n"
	s += "    • Source & Destination IPs with ports\n"
	s += "    • Traffic direction (→ outbound | ← inbound)\n"
	s += "    • TCP flags (SYN, ACK, FIN, RST, PSH, URG)\n"
	s += "    • HTTP status codes (200, 404, 500, etc.)\n"
	s += "    • Color-coded verdicts (\033[32m✅ FORWARDED\033[0m | \033[31m❌ DROPPED\033[0m)\n"
	s += "    • Flow statistics and counts\n"
	s += "  Requires: Cilium with Hubble enabled\n"
	s += "  Port-forward: cilium hubble port-forward &\n\n"

	s += "📊 METRICS VIEW (Resource Usage)\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  Shows real-time CPU and Memory usage\n"
	s += "  Requires: metrics-server addon\n"
	s += "  Minikube: minikube addons enable metrics-server\n\n"

	s += "💡 TIPS\n"
	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "  • Use 'e' to see pod events if something is wrong\n"
	s += "  • Use 'u' to check if pod is resource-starved\n"
	s += "  • Use 'n' to debug network connectivity issues\n"
	s += "  • Use 'f' in logs view for real-time tail -f behavior\n\n"

	s += "═══════════════════════════════════════════════════════════════════════\n"
	s += "Press any key to return to pod list\n"

	return s
}

// Message types for bubbletea
// These are sent back to Update() when async operations complete

// podsFetchedMsg is sent when pod data has been fetched from K8s
type podsFetchedMsg struct {
	pods []PodInfo
	err  error
}

// podDetailsFetchedMsg is sent when full pod details have been fetched
type podDetailsFetchedMsg struct {
	pod *corev1.Pod
	err error
}

// logsFetchedMsg is sent when logs have been fetched
type logsFetchedMsg struct {
	logs              []string
	containers        []string
	selectedContainer string
	err               error
}

// flowsFetchedMsg is sent when network flows have been fetched
type flowsFetchedMsg struct {
	flows []FlowInfo
	err   error
}

// eventsFetchedMsg is sent when events have been fetched
type eventsFetchedMsg struct {
	events []EventInfo
	err    error
}

// metricsFetchedMsg is sent when metrics have been fetched
type metricsFetchedMsg struct {
	metrics *MetricsInfo
	err     error
}

// logsRefreshMsg is sent periodically to refresh logs in follow mode
type logsRefreshMsg struct{}

// refreshTickMsg is sent every N seconds to trigger auto-refresh
type refreshTickMsg struct{}

// fetchPodsCmd returns a Cmd that fetches pods from K8s
// This runs asynchronously and sends podsFetchedMsg when done
func fetchPodsCmd(clientset *kubernetes.Clientset) tea.Cmd {
	return func() tea.Msg {
		if clientset == nil {
			return podsFetchedMsg{err: fmt.Errorf("kubernetes client not initialized")}
		}

		pods, err := fetchPods(clientset)
		if err != nil {
			return podsFetchedMsg{err: err}
		}
		return podsFetchedMsg{pods: pods}
	}
}

// fetchPodDetailsCmd returns a Cmd that fetches full details for a specific pod
// This runs asynchronously and sends podDetailsFetchedMsg when done
func fetchPodDetailsCmd(clientset *kubernetes.Clientset, namespace, name string) tea.Cmd {
	return func() tea.Msg {
		if clientset == nil {
			return podDetailsFetchedMsg{err: fmt.Errorf("kubernetes client not initialized")}
		}

		pod, err := fetchPodDetails(clientset, namespace, name)
		if err != nil {
			return podDetailsFetchedMsg{err: err}
		}
		return podDetailsFetchedMsg{pod: pod}
	}
}

// fetchLogsCmd returns a Cmd that fetches logs for a specific pod
// This runs asynchronously and sends logsFetchedMsg when done
func fetchLogsCmd(clientset *kubernetes.Clientset, namespace, name, container string, follow bool) tea.Cmd {
	return func() tea.Msg {
		if clientset == nil {
			return logsFetchedMsg{err: fmt.Errorf("kubernetes client not initialized")}
		}

		// Get container names first
		containers, err := getContainerNames(clientset, namespace, name)
		if err != nil {
			return logsFetchedMsg{err: err}
		}

		// If no container specified, use first one
		if container == "" && len(containers) > 0 {
			container = containers[0]
		}

		logs, err := fetchLogs(clientset, namespace, name, container, follow, 100)
		if err != nil {
			return logsFetchedMsg{err: err}
		}
		return logsFetchedMsg{logs: logs, containers: containers, selectedContainer: container}
	}
}

// containerListMsg is sent with list of containers
type containerListMsg struct {
	containers []string
	err        error
}

// fetchFlowsCmd returns a Cmd that fetches network flows for a specific pod
// This runs asynchronously and sends flowsFetchedMsg when done
func fetchFlowsCmd(namespace, name string) tea.Cmd {
	return func() tea.Msg {
		flows, err := fetchNetworkFlows(namespace, name)
		if err != nil {
			return flowsFetchedMsg{err: err}
		}
		return flowsFetchedMsg{flows: flows}
	}
}

// fetchEventsCmd returns a Cmd that fetches events for a specific pod
// This runs asynchronously and sends eventsFetchedMsg when done
func fetchEventsCmd(clientset *kubernetes.Clientset, namespace, name string) tea.Cmd {
	return func() tea.Msg {
		if clientset == nil {
			return eventsFetchedMsg{err: fmt.Errorf("kubernetes client not initialized")}
		}

		events, err := fetchEvents(clientset, namespace, name)
		if err != nil {
			return eventsFetchedMsg{err: err}
		}
		return eventsFetchedMsg{events: events}
	}
}

// fetchMetricsCmd returns a Cmd that fetches metrics for a specific pod
// This runs asynchronously and sends metricsFetchedMsg when done
func fetchMetricsCmd(clientset *kubernetes.Clientset, metricsClient *metricsclientset.Clientset, namespace, name string) tea.Cmd {
	return func() tea.Msg {
		if clientset == nil || metricsClient == nil {
			return metricsFetchedMsg{err: fmt.Errorf("kubernetes or metrics client not initialized")}
		}

		metrics, err := fetchMetrics(clientset, metricsClient, namespace, name)
		if err != nil {
			return metricsFetchedMsg{err: err}
		}
		return metricsFetchedMsg{metrics: metrics}
	}
}

// logsTickCmd returns a Cmd that sends logsRefreshMsg every 2 seconds for follow mode
func logsTickCmd() tea.Cmd {
	return tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
		return logsRefreshMsg{}
	})
}

// tickCmd returns a Cmd that sends refreshTickMsg every 3 seconds
func tickCmd() tea.Cmd {
	return tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
		return refreshTickMsg{}
	})
}

func main() {
	// Initialize debug logging
	debugFile, err := os.OpenFile("/tmp/k8s-debug-tui.log", os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0666)
	if err != nil {
		fmt.Printf("Failed to open debug log: %v\n", err)
		os.Exit(1)
	}
	defer debugFile.Close()
	debugLog = log.New(debugFile, "DEBUG: ", log.Ldate|log.Ltime|log.Lshortfile)
	debugLog.Println("=== K8s Debug TUI Starting ===")

	// Initialize K8s client
	clientset, err := initK8sClient()
	if err != nil {
		fmt.Printf("❌ Failed to initialize Kubernetes client: %v\n", err)
		fmt.Println("\nMake sure you have:")
		fmt.Println("  1. kubectl installed and configured")
		fmt.Println("  2. A valid kubeconfig at ~/.kube/config")
		fmt.Println("  3. Access to a Kubernetes cluster")
		os.Exit(1)
	}
	debugLog.Println("K8s client initialized successfully")

	// Initialize metrics client (may fail if metrics-server not installed)
	var metricsClient *metricsclientset.Clientset
	config, err := loadKubeconfig()
	if err == nil {
		metricsClient, err = metricsclientset.NewForConfig(config)
		if err != nil {
			debugLog.Printf("Warning: Failed to initialize metrics client: %v", err)
			// Don't exit, just won't have metrics view available
		} else {
			debugLog.Println("Metrics client initialized successfully")
		}
	}

	// Initialize the model
	m := model{
		pods:          []PodInfo{},
		view:          viewList,
		clientset:     clientset,
		metricsClient: metricsClient,
		loading:       true,
	}

	// Start the TUI
	debugLog.Println("Starting TUI...")
	p := tea.NewProgram(m)
	if _, err := p.Run(); err != nil {
		fmt.Printf("Error: %v\n", err)
		debugLog.Printf("TUI error: %v", err)
		os.Exit(1)
	}
	debugLog.Println("TUI exited normally")
}
