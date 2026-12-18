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

## Test: Send http /coffee traffic

```text
Requests      [total, rate, throughput]         6000, 100.02, 100.02
Duration      [total, attack, wait]             59.991s, 59.99s, 1.082ms
Latencies     [min, mean, 50, 90, 95, 99, max]  718.958µs, 1.073ms, 1.04ms, 1.241ms, 1.315ms, 1.611ms, 10.522ms
Bytes In      [total, mean]                     956010, 159.34
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:6000  
Error Set:
```

![http-oss.png](http-oss.png)

## Test: Send https /tea traffic

```text
Requests      [total, rate, throughput]         6000, 100.02, 100.02
Duration      [total, attack, wait]             59.991s, 59.99s, 1.221ms
Latencies     [min, mean, 50, 90, 95, 99, max]  706.625µs, 1.131ms, 1.113ms, 1.315ms, 1.393ms, 1.678ms, 17.071ms
Bytes In      [total, mean]                     919958, 153.33
Bytes Out     [total, mean]                     0, 0.00
Success       [ratio]                           100.00%
Status Codes  [code:count]                      200:6000  
Error Set:
```

![https-oss.png](https-oss.png)
