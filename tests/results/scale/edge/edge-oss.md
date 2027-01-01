# Results

## Test environment

NGINX Plus: false

NGINX Gateway Fabric:

- Commit: f1e2ae8d8e3260d9dccb1489d9de1140f2a0e607
- Date: 2026-12-30T11:31:06Z
- Dirty: false

GKE Cluster:

- Node count: 12
- k8s version: v1.36.6-gke.1146000
- vCPUs per node: 16
- RAM per node: 65848224Ki
- Max pods per node: 110
- Zone: us-west1-b
- Instance Type: n2d-standard-16

## Test TestScale_Listeners

### Event Batch Processing

- Total: 1282
- Average Time: 8ms
- Event Batch Processing distribution:
	- 500.0ms: 1273
	- 1000.0ms: 1282
	- 5000.0ms: 1282
	- 10000.0ms: 1282
	- 30000.0ms: 1282
	- +Infms: 1282

### Errors

- NGF errors: 13
- NGF container restarts: 0
- NGINX errors: 0
- NGINX container restarts: 0

### Graphs and Logs

See [output directory](./TestScale_Listeners) for more details.
The logs are attached only if there are errors.

## Test TestScale_HTTPSListeners

### Event Batch Processing

- Total: 1350
- Average Time: 11ms
- Event Batch Processing distribution:
	- 500.0ms: 1335
	- 1000.0ms: 1350
	- 5000.0ms: 1350
	- 10000.0ms: 1350
	- 30000.0ms: 1350
	- +Infms: 1350

### Errors

- NGF errors: 21
- NGF container restarts: 0
- NGINX errors: 0
- NGINX container restarts: 0

### Graphs and Logs

See [output directory](./TestScale_HTTPSListeners) for more details.
The logs are attached only if there are errors.

## Test TestScale_HTTPRoutes

### Event Batch Processing

- Total: 2073
- Average Time: 77ms
- Event Batch Processing distribution:
	- 500.0ms: 2013
	- 1000.0ms: 2073
	- 5000.0ms: 2073
	- 10000.0ms: 2073
	- 30000.0ms: 2073
	- +Infms: 2073

### Errors

- NGF errors: 0
- NGF container restarts: 0
- NGINX errors: 0
- NGINX container restarts: 0

### Graphs and Logs

See [output directory](./TestScale_HTTPRoutes) for more details.
The logs are attached only if there are errors.

## Test TestScale_UpstreamServers

### Event Batch Processing

- Total: 136
- Average Time: 156ms
- Event Batch Processing distribution:
	- 500.0ms: 122
	- 1000.0ms: 136
	- 5000.0ms: 136
	- 10000.0ms: 136
	- 30000.0ms: 136
	- +Infms: 136

### Errors

- NGF errors: 1
- NGF container restarts: 0
- NGINX errors: 0
- NGINX container restarts: 0

### Graphs and Logs

See [output directory](./TestScale_UpstreamServers) for more details.
The logs are attached only if there are errors.

## Test TestScale_HTTPMatches

```text
Requests      [total, rate, throughput]         30000, 1000.04, 1000.01
Duration      [total, attack, wait]             30s, 29.999s, 728.301µs
Latencies     [min, mean, 50, 90, 95, 99, max]  585.355µs, 772.711µs, 752.252µs, 863.119µs, 911.557µs, 1.085ms, 17.734ms
Bytes In      [total, mean]                     4800000, 160.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```
```text
Requests      [total, rate, throughput]         30000, 1000.04, 1000.01
Duration      [total, attack, wait]             30s, 29.999s, 864.743µs
Latencies     [min, mean, 50, 90, 95, 99, max]  678.951µs, 903.909µs, 879.249µs, 1.009ms, 1.072ms, 1.271ms, 21.482ms
Bytes In      [total, mean]                     4800000, 160.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```
