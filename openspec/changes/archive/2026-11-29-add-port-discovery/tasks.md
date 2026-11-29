## 1. Discovery

- [x] 1.1 Add `pkg/listen` to read services' listening sockets from the server's `/proc`, through each container's process ID, without root
- [x] 1.2 Watch services after start until their declared ports listen, their open ports are stable, or a timeout passes
- [x] 1.3 Report loopback-only listeners and unused declared ports

## 2. Opening ports

- [x] 2.1 Remember discovered ports in `.offload/ports.json` (not synced), apply them when preparing, and drop or move them when they no longer apply
- [x] 2.2 Publish discovered ports by recreating only the affected services, and add forwards that belong to the running project
- [x] 2.3 Print the `ports` line to add to `offload.yml`

## 3. Verification

- [x] 3.1 Unit tests for parsing, the probe script, discovery decisions, and remembered ports
- [x] 3.2 Run on a Linux server: a service on another port, a service without ports, a loopback-only service, restart with remembered ports, and `offload down`
- [x] 3.3 Document ports in the user guide
