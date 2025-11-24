# k8s-debug-tui

**A terminal UI for debugging Kubernetes with eBPF-powered network observability**



![License](https://img.shields.io/badge/license-MIT-blue.svg)
![Go](https://img.shields.io/badge/Go-1.21+-00ADD8?logo=go)
![eBPF](https://img.shields.io/badge/eBPF-Powered-orange)

---

## The Problem

Debugging Kubernetes issues typically requires juggling multiple terminal windows and commands:

```bash
kubectl get pods -A --watch
kubectl logs pod-name -f
kubectl describe pod pod-name
kubectl top pods
# ... and many more
```

This fragmented workflow slows down troubleshooting, especially for network-related issues where you need visibility into actual traffic flows between pods.

## The Solution

**k8s-debug-tui** brings everything into a single, interactive terminal interface with real-time updates and eBPF-powered network flow visibility.

```bash
k8s-debug-tui
# One command. All the information. No context switching.
```

---

## Features

### Core Debugging
- 📊 **Real-time Pod Monitoring** - Live status updates across all namespaces with color-coded health indicators
- 📝 **Live Log Streaming** - Follow logs in real-time with multi-container support
- 🔍 **Event Tracking** - See Kubernetes events for debugging pod lifecycle issues
- 📈 **Resource Metrics** - CPU and memory usage with visual progress bars and alerts

### eBPF/Cilium Integration ✨
- 🌐 **Network Flow Visibility** - See actual network traffic between pods using Cilium Hubble
- 🔬 **L7 Protocol Inspection** - HTTP method, URL, and status code detection
- 🚦 **Traffic Direction Tracking** - Distinguish inbound vs outbound flows
- 🛡️ **Network Policy Debugging** - Highlight DROPPED flows for policy troubleshooting
- 🔍 **TCP State Monitoring** - View TCP flags (SYN, ACK, FIN, RST, PSH) for connection analysis

### User Experience
- ⌨️ **Keyboard-Driven Navigation** - Fast, efficient workflow
- 🎨 **Color-Coded Interface** - ANSI colors for instant visual feedback
- 📊 **Flow Statistics** - Real-time metrics on network activity
- ❓ **Built-in Help** - Comprehensive keybinding guide

---

## Why eBPF Matters Here

Traditional Kubernetes debugging tools only show you pod metadata and logs. **They can't see the actual network traffic.**

With eBPF and Cilium Hubble, k8s-debug-tui provides:

1. **True Network Visibility** - See every packet flow between pods at L3/L4/L7
2. **Zero Application Changes** - No sidecar injection or code instrumentation needed
3. **Kernel-Level Accuracy** - eBPF programs capture traffic directly in the Linux kernel
4. **Production-Safe** - Minimal performance overhead, safe for live clusters

**Example: Debugging a failing microservice**

Instead of guessing why Service A can't reach Service B, you can:
- Press `n` to view network flows
- See if packets are being DROPPED (network policy issue)
- Check TCP flags to see if connections are resetting
- View HTTP status codes to identify application-level failures

---

## Quick Start

### Prerequisites
- Kubernetes cluster (minikube, kind, or any cluster)
- kubectl configured
- Go 1.21+ (for building)
- **For network flows**: Cilium installed with Hubble enabled

### Installation

```bash
# Clone the repository
git clone
cd k8s-debug-tui

# Build
go build -o k8s-debug-tui main.go

# Run
./k8s-debug-tui
```

### Demo Setup (Local Testing)

```bash
# One-command setup with test pods
./demo_setup.sh

# Generate traffic for testing network flows
./demo_traffic.sh &

# Launch the TUI
./k8s-debug-tui
```

---

## Usage

### Keybindings

**Navigation (Pod List)**
- `↑` / `k` - Move up
- `↓` / `j` - Move down
- `r` - Refresh pod list
- `q` - Quit

**View Pod Information**
- `Enter` - Detailed pod information
- `l` - Container logs
- `e` - Kubernetes events
- `u` / `m` - Resource usage (CPU/Memory)
- `n` - Network flows (eBPF/Hubble)
- `?` / `h` - Help screen

**Logs View**
- `r` - Refresh logs
- `f` - Toggle follow mode
- `Tab` / `c` - Switch container
- `Esc` / `q` - Back to list

---

## eBPF/Cilium Setup

### Installing Cilium with Hubble

```bash
# Install Cilium CLI
brew install cilium-cli  # macOS
# or follow: https://docs.cilium.io/en/stable/gettingstarted/k8s-install-default/

# Install Cilium on your cluster
cilium install

# Enable Hubble
cilium hubble enable --ui

# Port-forward Hubble for local access
cilium hubble port-forward &
```

### Verify Hubble

```bash
# Install Hubble CLI
brew install hubble  # macOS

# Test connection
hubble status

# View flows
hubble observe
```

Once Hubble is running, press `n` in k8s-debug-tui to see network flows!

---

## Network Flow Display

The network view shows rich, color-coded information:

```
📊 Flow Statistics:
   Total: 42 flows (showing last 20)
   Direction: 28 → outbound | 14 ← inbound
   Verdict: ✅ 40 forwarded | ❌ 2 dropped

[13:15:42] → TCP
  From: default/busybox (10.0.0.141:45678)
  To:   default/nginx (10.0.0.157:80)
  Verdict: ✅ FORWARDED | Flags: [SYN,ACK]
  Info: HTTP GET /api/users → 200
  ──────────────────────────────────────────────────────────────────────

[13:15:43] → TCP
  From: default/app (10.0.0.156:52341)
  To:   default/database (10.0.0.142:5432)
  Verdict:  ❌ DROPPED  
  Info: Connection refused by network policy
  ══════════════════════════════════════════════════════════════════════
```

**Color Coding:**
- ✅ Green = FORWARDED (allowed)
- ❌ Red = DROPPED (blocked by policy)
- → Blue = Outbound traffic
- ← Cyan = Inbound traffic

---

## Architecture

```
┌─────────────────────────────────────────────────────────────────────┐
│                         k8s-debug-tui                              │
│                    (Bubbletea TUI Framework)                        │
└────────────┬────────────────────────────────────┬───────────────────┘
             │                                    │
             │                                    │
    ┌────────▼────────┐                  ┌────────▼────────┐
    │  Kubernetes API │                  │  Hubble gRPC    │
    │   (client-go)   │                  │     Client      │
    └────────┬────────┘                  └────────┬────────┘
             │                                    │
             │                                    │
    ┌────────▼────────┐                  ┌────────▼────────┐
    │   K8s Cluster   │                  │ Cilium/eBPF     │
    │  (Pods, Events) │                  │ (Network Flows) │
    └─────────────────┘                  └─────────────────┘
```

---

## Technology Stack

- **Go** - Core language
- **Bubbletea** - Terminal UI framework
- **client-go** - Kubernetes API client
- **Cilium/Hubble** - eBPF-based network observability
- **gRPC** - Hubble API communication
- **metrics-server** - Resource usage data

---

##  Category

**"Better Debugging and Troubleshooting Tools"**

This project demonstrates:
- ✅ Deep integration with eBPF/Cilium for network observability
- ✅ Solving real-world Kubernetes debugging pain points
- ✅ Production-ready tool with professional UX
- ✅ Novel use of eBPF data in an interactive TUI
- ✅ Network policy debugging capabilities

---

## What Makes This Special

### Beyond kubectl
While `kubectl` gives you static snapshots, k8s-debug-tui provides:
- Real-time updates in a single view
- Network flow visibility (impossible with kubectl alone)
- L7 protocol inspection
- Color-coded alerts for issues

### Beyond Hubble CLI
While `hubble observe` streams flows, k8s-debug-tui:
- Correlates flows with pod context
- Filters flows per-pod automatically
- Provides flow statistics and direction analysis
- Integrates with logs, events, and metrics in one interface

### Production-Ready
- Handles large clusters efficiently
- Graceful fallbacks when Hubble isn't available
- Clear error messages and loading states
- Comprehensive help system

---

## Demo Video

📹 [https://youtu.be/nX-4-mCfJbk](#) _(Coming soon)_

**What the video demonstrates:**
1. Quick navigation through pods
2. Log streaming with follow mode
3. Network flow inspection with eBPF
4. DROPPED flow debugging
5. HTTP status code visibility
6. Resource usage monitoring

---

## Use Cases

1. **Microservice Debugging** - Track requests between services
2. **Network Policy Testing** - See which flows are being dropped
3. **Performance Troubleshooting** - Correlate high CPU with network activity
4. **Security Auditing** - Monitor unauthorized connection attempts
5. **Development Workflow** - Fast feedback loop during local development

---

## Roadmap

Future enhancements:
- [ ] DNS query tracking
- [ ] Multi-cluster support
- [ ] Flow filtering and search
- [ ] Export flows to JSON
- [ ] Custom dashboards
- [ ] Pod exec shell integration

---

## Contributing

Contributions welcome! This project was built during the eBPF Summit Hackathon and is open for community improvements.

---

## License

MIT License - See [LICENSE](LICENSE) file

---

## Acknowledgments

- **Cilium Team** - For the amazing Hubble observability platform
- **eBPF Community** - For making kernel-level observability accessible
- **Bubbletea** - For the excellent TUI framework


