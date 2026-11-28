
Project Concept Document: Peer-to-Peer Remote Compute & Local Port-Forwarding Marketplace


1. Executive Summary

This project is a cross-platform desktop application and peer-to-peer (P2P) compute marketplace that allows developers to offload heavy computing workloads (Docker containers, AI/ML models, databases, and builds) to remote computers while interacting with them seamlessly on their local machine via automatically forwarded ports (localhost).
It creates a two-sided economy:
• Developers (Renters) keep their laptops cool, quiet, and fast by running resource-heavy projects on powerful remote hardware with zero manual YAML or SSH configuration.
• Hosts (Providers) monetize their idle desktop PCs, workstations, or home servers by installing a lightweight agent that securely rents out their CPU, RAM, and GPU capacity.

2. Core Value Proposition

• Zero-Config Automation: Automatically scans local project folders (docker-compose.yml, Dockerfile) to detect required services, volumes, and ports, generating sync and tunnel configurations behind the scenes.
• Native Local Experience: Developers edit files locally in their favorite IDE and open running apps in their local browser (http://localhost:3000), while 100% of the execution happens remotely.
• Monetization of Idle Hardware: Turns any personal computer or spare server into a revenue-generating cloud node without requiring complex router configuration or static IP addresses.

3. System Architecture & Components


A. The Developer Client (Desktop UI App)

• Tech Stack: Tauri or Electron with a modern web frontend (React/Svelte).
• Auto-Configuration Engine: Parses docker-compose.yml and Dockerfile to extract exposed ports and ignore heavy dependency folders (node_modules, .venv).
• Real-Time Sync & Tunneling: Embeds the open-source Mutagen engine to mirror local code changes to the remote host in real time and establish encrypted local port tunnels.
• Marketplace Browser & Logs: Displays available Host machines (filtered by GPU, CPU, RAM, and hourly price), active session health, and live streamed container logs.

B. The Host Agent (Provider Background App)

• Hardware Discovery: Automatically benchmarks and reports the Host's CPU cores, RAM, disk space, and GPU specs to the central platform.
• Sandboxed Execution: Runs incoming developer workloads inside strictly isolated Docker containers (or microVMs like gVisor/Firecracker) with hard CPU, memory, and disk quotas so workloads cannot access the Host's personal files or local network.
• Zero-Configuration Networking: Integrates an embedded mesh VPN (such as WireGuard or Tailscale tsnet) to bypass home routers and firewalls (NAT traversal) without requiring Hosts to open router ports.

C. Central Marketplace & Billing Backend

• Node Registry & Matchmaking: Tracks online Hosts, availability, uptime reputation, and pricing tiers.
• Usage Metering: Tracks exact compute duration (billed per minute or per hour) from session start to termination.
• Payments & Payouts: Uses Stripe to charge Developers and Stripe Connect to disburse earnings to Hosts, retaining a platform commission (e.g., 10%–20%).

4. End-to-End User Workflow

1. Host Onboarding: A user installs the Host Agent on their powerful PC, sets their resource limits and hourly price, and marks the machine as "Available."
2. Project Selection: A Developer opens the Desktop Client, drags in their local project folder, and the app automatically detects the required ports and containers.
3. Node Selection & Connection: The Developer selects a Host from the marketplace. The central backend establishes a private encrypted WireGuard tunnel between the two machines.
4. Sync & Execution: The embedded Mutagen engine syncs the Developer's source code to an isolated Docker container on the Host, starts the workload, and maps the remote ports to the Developer's localhost.
5. Active Development: Every time the Developer saves a file locally, Mutagen syncs the diff in milliseconds, the remote container reloads, and the Developer views the result on localhost.
6. Termination & Settlement: When the Developer clicks "Stop," the remote container is wiped, the tunnel closes, and billing stops automatically.

5. Intellectual Property, Licensing & Branding

• Core Engine License (MIT): The underlying file-sync and port-forwarding engine is built on Mutagen's MIT-licensed core, which explicitly permits commercial use, private forks, modification, and rebranding.
• License Compliance: Any SSPL-licensed optional sidecar files from Mutagen must be excluded. The distributed desktop app simply includes Mutagen's MIT copyright notice in a THIRD-PARTY-LICENSES.txt file or "About" screen.
• Proprietary Ownership: Your UI, auto-configuration parser, Host isolation agent, mesh networking orchestration, and marketplace backend remain 100% proprietary and closed-source under your own commercial license/EULA.
• Branding: Marketed under an original brand name (e.g., OffloadDev, CloudRig, or BeamPort) without using the "Mutagen" trademark in the product title.

6. Phased Go-To-Market Roadmap


Phase 1: Private Workflow Tool (MVP)

• Goal: Launch the Desktop Client for individual developers and teams connecting to their own second PC or cloud VPS (via SSH).
• Value: Validates the docker-compose auto-generator, UI experience, and Mutagen stability with zero marketplace security or payment liability.

Phase 2: Host Agent & Mesh Networking (Beta)

• Goal: Release the Host Agent with Docker isolation and automated WireGuard NAT traversal.
• Value: Allows trusted users or beta testers to share compute across home networks seamlessly.

Phase 3: Public Compute Marketplace (Full Launch)

• Goal: Launch the public Host directory, reputation scoring, per-minute metering, and automated Stripe payouts.
• Value: Unlocks recurring commission revenue and scales hardware supply globally through community Hosts.

7. Key Risks & Mitigations

• Host Security (Malicious Code): Enforce strict non-root Docker containers, network egress filtering (blocking spam/crypto-mining ports), and resource caps.
• Developer Code Privacy: Clearly label community Hosts vs. verified data-center Hosts, and wipe all container volumes immediately upon session termination.
• Connection Reliability: Implement automatic session pause/stop safeguards if a Host disconnects unexpectedly so Developers are never overcharged.
