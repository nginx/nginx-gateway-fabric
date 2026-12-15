# Results

## Test environment

NGINX Plus: false

NGINX Gateway Fabric:

- Commit: c39dcdc656fb227705c0c0e884e5323627bc818b
- Date: 2026-12-15T09:25:15Z
- Dirty: false

GKE Cluster:

- Node count: 12
- k8s version: v1.36.6-gke.1146000
- vCPUs per node: 16
- RAM per node: 65848228Ki
- Max pods per node: 110
- Zone: us-west1-b
- Instance Type: n2d-standard-16

## Test TestScale_Listeners

### Event Batch Processing

- Total: 1285
- Average Time: 11ms
- Event Batch Processing distribution:
	- 500.0ms: 1271
	- 1000.0ms: 1285
	- 5000.0ms: 1285
	- 10000.0ms: 1285
	- 30000.0ms: 1285
	- +Infms: 1285

### Errors

- NGF errors: 24
- NGF container restarts: 0
- NGINX errors: 0
- NGINX container restarts: 0

### Graphs and Logs

See [output directory](./TestScale_Listeners) for more details.
The logs are attached only if there are errors.

## Test TestScale_HTTPSListeners

### Event Batch Processing

- Total: 1349
- Average Time: 9ms
- Event Batch Processing distribution:
	- 500.0ms: 1341
	- 1000.0ms: 1349
	- 5000.0ms: 1349
	- 10000.0ms: 1349
	- 30000.0ms: 1349
	- +Infms: 1349

### Errors

- NGF errors: 23
- NGF container restarts: 0
- NGINX errors: 0
- NGINX container restarts: 0

### Graphs and Logs

See [output directory](./TestScale_HTTPSListeners) for more details.
The logs are attached only if there are errors.

## Test TestScale_HTTPRoutes

### Event Batch Processing

- Total: 2073
- Average Time: 78ms
- Event Batch Processing distribution:
	- 500.0ms: 2005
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

- Total: 94
- Average Time: 199ms
- Event Batch Processing distribution:
	- 500.0ms: 77
	- 1000.0ms: 94
	- 5000.0ms: 94
	- 10000.0ms: 94
	- 30000.0ms: 94
	- +Infms: 94

### Errors

- NGF errors: 2
- NGF container restarts: 0
- NGINX errors: 0
- NGINX container restarts: 0

### Graphs and Logs

See [output directory](./TestScale_UpstreamServers) for more details.
The logs are attached only if there are errors.

## Test TestScale_HTTPMatches

```text
Requests      [total, rate, throughput]         30000, 1000.05, 1000.02
Duration      [total, attack, wait]             30s, 29.999s, 938.302µs
Latencies     [min, mean, 50, 90, 95, 99, max]  669.123µs, 1.062ms, 922.253µs, 1.079ms, 1.162ms, 1.582ms, 58.607ms
Bytes In      [total, mean]                     4830000, 161.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```
```text
Requests      [total, rate, throughput]         30000, 1000.01, 999.98
Duration      [total, attack, wait]             30.001s, 30s, 943.983µs
Latencies     [min, mean, 50, 90, 95, 99, max]  773.266µs, 1.036ms, 1.012ms, 1.152ms, 1.218ms, 1.412ms, 21.991ms
Bytes In      [total, mean]                     4830000, 161.00
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:30000  
Error Set:
```
