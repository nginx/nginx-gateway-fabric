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

## Test 1: Resources exist before startup - NumResources 30

### Time to Ready

Time To Ready Description: From when NGF starts to when the NGINX configuration is fully configured
- TimeToReadyTotal: 48s

### Event Batch Processing

- Event Batch Total: 25
- Event Batch Processing Average Time: 1ms
- Event Batch Processing distribution:
	- 500.0ms: 25
	- 1000.0ms: 25
	- 5000.0ms: 25
	- 10000.0ms: 25
	- 30000.0ms: 25
	- +Infms: 25

### NGINX Error Logs

## Test 1: Resources exist before startup - NumResources 150

### Time to Ready

Time To Ready Description: From when NGF starts to when the NGINX configuration is fully configured
- TimeToReadyTotal: 48s

### Event Batch Processing

- Event Batch Total: 26
- Event Batch Processing Average Time: 4ms
- Event Batch Processing distribution:
	- 500.0ms: 26
	- 1000.0ms: 26
	- 5000.0ms: 26
	- 10000.0ms: 26
	- 30000.0ms: 26
	- +Infms: 26

### NGINX Error Logs

## Test 2: Start NGF, deploy Gateway, wait until NGINX agent instance connects to NGF, create many resources attached to GW - NumResources 30

### Time to Ready

Time To Ready Description: From when NGINX receives the first configuration created by NGF to when the NGINX configuration is fully configured
- TimeToReadyTotal: 23s

### Event Batch Processing

- Event Batch Total: 406
- Event Batch Processing Average Time: 17ms
- Event Batch Processing distribution:
	- 500.0ms: 402
	- 1000.0ms: 406
	- 5000.0ms: 406
	- 10000.0ms: 406
	- 30000.0ms: 406
	- +Infms: 406

### NGINX Error Logs

## Test 2: Start NGF, deploy Gateway, wait until NGINX agent instance connects to NGF, create many resources attached to GW - NumResources 150

### Time to Ready

Time To Ready Description: From when NGINX receives the first configuration created by NGF to when the NGINX configuration is fully configured
- TimeToReadyTotal: 117s

### Event Batch Processing

- Event Batch Total: 1830
- Event Batch Processing Average Time: 14ms
- Event Batch Processing distribution:
	- 500.0ms: 1829
	- 1000.0ms: 1830
	- 5000.0ms: 1830
	- 10000.0ms: 1830
	- 30000.0ms: 1830
	- +Infms: 1830

### NGINX Error Logs
