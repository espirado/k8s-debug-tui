#!/bin/bash
set -e

echo "╔═══════════════════════════════════════════════════════════════════════╗"
echo "║           k8s-debug-tui Demo Setup                                   ║"
echo "╚═══════════════════════════════════════════════════════════════════════╝"
echo ""

# Check prerequisites
echo "🔍 Checking prerequisites..."

if ! command -v kubectl &> /dev/null; then
    echo "❌ kubectl not found. Please install kubectl first."
    exit 1
fi

if ! kubectl cluster-info &> /dev/null; then
    echo "❌ Cannot connect to Kubernetes cluster."
    echo "   Make sure your cluster is running (minikube start / kind create cluster)"
    exit 1
fi

echo "✅ kubectl connected to cluster"

# Check if Cilium is installed
if ! kubectl get pods -n kube-system | grep -q cilium; then
    echo "⚠️  Cilium not detected. Network flows view will not work."
    echo "   Install with: cilium install"
else
    echo "✅ Cilium detected"
fi

echo ""
echo "📦 Creating demo pods..."

# Create nginx pod
if kubectl get pod nginx &> /dev/null; then
    echo "   nginx already exists"
else
    kubectl run nginx --image=nginx:alpine --port=80
    echo "   ✅ nginx created"
fi

# Create redis pod
if kubectl get pod redis &> /dev/null; then
    echo "   redis already exists"
else
    kubectl run redis --image=redis:alpine --port=6379
    echo "   ✅ redis created"
fi

# Create busybox pod
if kubectl get pod busybox &> /dev/null; then
    echo "   busybox already exists"
else
    kubectl run busybox --image=busybox:latest --command -- sleep 3600
    echo "   ✅ busybox created"
fi

echo ""
echo "⏳ Waiting for pods to be ready..."
kubectl wait --for=condition=ready pod nginx --timeout=60s
kubectl wait --for=condition=ready pod redis --timeout=60s
kubectl wait --for=condition=ready pod busybox --timeout=60s
echo "✅ All pods are ready!"

echo ""
echo "╔═══════════════════════════════════════════════════════════════════════╗"
echo "║                    Demo Environment Ready!                           ║"
echo "╚═══════════════════════════════════════════════════════════════════════╝"
echo ""
echo "🚀 Next Steps:"
echo ""
echo "1. Start traffic generation (optional):"
echo "   ./demo_traffic.sh"
echo ""
echo "2. Launch the TUI:"
echo "   ./k8s-debug-tui"
echo ""
echo "3. Try these keys in the TUI:"
echo "   ↑/↓  - Navigate pods"
echo "   l    - View logs"
echo "   n    - View network flows (requires Cilium)"
echo "   e    - View events"
echo "   u    - View resource usage"
echo "   ?    - Show help"
echo ""
echo "📹 Perfect for demo videos!"
echo ""

