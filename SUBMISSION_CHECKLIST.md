# eBPF Summit Hackathon Submission Checklist

## 📹 Demo Video (~3 minutes)

- [ ] Record screen with terminal
- [ ] Show project intro (15 sec)
- [ ] Demo pod navigation (30 sec)
- [ ] Demo log streaming (30 sec)
- [ ] **Demo network flows with eBPF** (60 sec) - KEY FEATURE!
  - [ ] Show flow statistics
  - [ ] Show DROPPED flows (if any)
  - [ ] Show HTTP status codes
  - [ ] Explain eBPF advantage
- [ ] Demo help screen (15 sec)
- [ ] Closing remarks (30 sec)
- [ ] Upload to YouTube/Vimeo
- [ ] Add link to README

## 📝 Project Description

Category: **Better Debugging and Troubleshooting Tools**

- [ ] Write clear description (use README "Why eBPF Matters" section)
- [ ] Explain what it does
- [ ] Explain who it's for (K8s operators, SREs, developers)
- [ ] Explain why it fits the category
- [ ] Emphasize eBPF/Cilium integration

## 🔗 GitHub Repository

- [ ] Create public GitHub repository
- [ ] Push clean code
- [ ] Update README with correct GitHub username/URL
- [ ] Add demo video link to README
- [ ] Verify all links work
- [ ] Add topics/tags: `ebpf`, `kubernetes`, `cilium`, `tui`, `debugging`

## 🎯 Hackathon Requirements

- [x] Project related to eBPF ✓ (Uses Cilium Hubble for network flows)
- [x] Project related to Cilium ✓ (Deep integration with Hubble)
- [x] New project built during hackathon ✓
- [ ] Submission includes demo video
- [ ] Submission includes code repository link
- [ ] Submission includes clear description

## 📊 Key Points to Emphasize

When submitting, highlight:
1. **eBPF Integration**: Uses Cilium Hubble for kernel-level network observability
2. **L7 Inspection**: HTTP protocol detection via eBPF
3. **Network Policy Debugging**: Visualize DROPPED flows
4. **Production-Ready**: Professional UX, comprehensive features
5. **Solves Real Problems**: Unified debugging interface vs. fragmented kubectl commands

## 🎥 Demo Script

```
1. "Hi, I built k8s-debug-tui for the eBPF Summit Hackathon"
2. "The problem: debugging K8s requires many kubectl commands"
3. "My solution: unified TUI with eBPF-powered network flows"
4. [Launch TUI] "Here's the interface - real-time pod monitoring"
5. [Press 'l'] "Live log streaming with follow mode"
6. [Press 'n'] "But here's the magic - eBPF network flows via Cilium"
7. "See actual traffic between pods - impossible with kubectl alone"
8. "Source/dest IPs, HTTP status codes, TCP flags"
9. "DROPPED flows highlighted in red - perfect for network policy debugging"
10. "All powered by eBPF running in the kernel"
11. "Thank you! Link in description."
```

## 🚀 Before Submitting

- [ ] Test `./demo_setup.sh` works on clean cluster
- [ ] Test `./demo_traffic.sh` generates flows
- [ ] Verify binary builds: `go build -o k8s-debug-tui main.go`
- [ ] Verify network flows show with Cilium installed
- [ ] Verify graceful fallback when Cilium not available
- [ ] Proofread README for typos
- [ ] Check all links in README work

## 📧 Submission Form Fields

Prepare these in advance:

**Project Name**: k8s-debug-tui

**Category**: Better Debugging and Troubleshooting Tools

**Short Description** (1-2 sentences):
```
A terminal UI for debugging Kubernetes with eBPF-powered network observability. 
Uses Cilium Hubble to provide real-time visibility into network flows, HTTP 
status codes, and dropped packets - all in a single interface.
```

**Long Description**: Copy from README

**GitHub URL**: https://github.com/YOUR_USERNAME/k8s-debug-tui

**Demo Video URL**: [Your video link]

**eBPF/Cilium Relevance**:
```
Deep integration with Cilium Hubble for eBPF-based network flow visibility. 
The tool captures kernel-level network events via eBPF and presents them in 
an interactive TUI, enabling debugging workflows impossible with traditional 
Kubernetes tools.
```

---

Good luck! 🍀

