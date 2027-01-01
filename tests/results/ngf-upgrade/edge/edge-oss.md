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

## Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         6000, 100.02, 100.02
Duration      [total, attack, wait]             59.991s, 59.99s, 1.092ms
Latencies     [min, mean, 50, 90, 95, 99, max]  673.686µs, 1.003ms, 980.966µs, 1.134ms, 1.188ms, 1.355ms, 10.595ms
Bytes In      [total, mean]                     925951, 154.33
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:6000  
Error Set:
```

![https-oss.png](https-oss.png)

## Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         6000, 100.02, 100.01
Duration      [total, attack, wait]             59.991s, 59.99s, 1.168ms
Latencies     [min, mean, 50, 90, 95, 99, max]  707.056µs, 966.03µs, 950.562µs, 1.088ms, 1.144ms, 1.298ms, 3.717ms
Bytes In      [total, mean]                     961993, 160.33
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:6000  
Error Set:
```

![http-oss.png](http-oss.png)
