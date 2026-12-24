---
name: Bug report
about: Create a report to help us improve
title: ''
labels: 'bug'
assignees: ''

---
Before you continue filling out this report, please:
- Search [open and closed issues](https://github.com/nginx/nginx-gateway-fabric/issues?q=is%3Aissue) (by error message or resource, e.g. `HTTPRoute` / `NginxProxy`) to make sure this hasn't already been reported 🙌
- Post general usage or configuration questions in [GitHub Discussions](https://github.com/nginx/nginx-gateway-fabric/discussions) instead of opening a bug report.
- Confirm whether this still reproduces on the [latest release](https://github.com/nginx/nginx-gateway-fabric/releases/latest).

Remember to redact any sensitive information such as authentication credentials and/or license keys!


**Describe the bug**
A clear and concise description of what the bug is.

**To Reproduce**
Steps to reproduce the behavior:
1. Configure NGINX Gateway Fabric (if specific flags, Helm values, or configs are required)
2. Apply minimal `Gateway`, `Route`, `Service`, or NGINX Gateway Fabric CRD YAML needed to reproduce:
```yaml

```
3. Send request / run command (e.g. `curl -v http://...` or `kubectl` command)
4. See error

**Expected behavior**
A clear and concise description of what you expected to happen.

**Actual behavior**
Details of what actually happened, including error messages, HTTP status codes, or log snippets.
- **Frequency:** *(Always reproducible / Intermittent)*
- **Regression:** *(Did this work in a previous NGINX Gateway Fabric version? If so, which one?)*

**Your environment**
Please provide your environment details using **one** of the following options:

**Option 1: Support package (recommended)**
Run F5's [Kubernetes Support Package](https://docs.f5.com/nginx-instance-manager/support/k8s-support-package/) (`nginx-supportpkg-for-k8s`) to automatically collect cluster info, Helm details, resources, pod logs, and `nginx -T` output, then attach the generated archive here. *(Note: the tool excludes Kubernetes Secrets, though you should still review the archive for any sensitive data before sharing.)*

**Option 2: Manual details**
If you cannot run the support package, please provide the following. Replace `<nginx-gateway-namespace>` (default: `nginx-gateway`), `<control-plane-pod>`, and `<gateway-namespace>/<nginx-pod>` with your values. To list pods, run `kubectl get pods -A -l app.kubernetes.io/name=nginx-gateway-fabric` (control plane) and `kubectl get pods -A -l gateway.networking.k8s.io/gateway-name` (data plane):
- **NGINX Gateway Fabric version / commit:** *(e.g. `v2.9.1`, or check the first log line of the control plane pod: `kubectl -n <nginx-gateway-namespace> logs <control-plane-pod> | head -n 1`)*
- **NGINX edition & version:** *(e.g. NGINX OSS 1.31.10 or NGINX Plus R37.3)*
- **Installation method & custom config:** *(Helm with any non-default values, manifests, or Operator)*
- **Gateway API version & channel:** *(e.g. `v1.7.0` standard or experimental)*
- **Kubernetes version & platform:** *(Output of `kubectl version` and platform, e.g. `kind`, Minikube, EKS, GKE, AKS, OpenShift)*
- **How traffic reaches NGINX:** *(e.g. `LoadBalancer` Service, `NodePort`, `port-forward`)*
- **NGINX Gateway Fabric control plane logs:** `kubectl -n <nginx-gateway-namespace> logs <control-plane-pod>`
- **NGINX data plane logs:** `kubectl -n <gateway-namespace> logs <nginx-pod> -c nginx`
- **NGINX configuration:** `kubectl -n <gateway-namespace> exec <nginx-pod> -c nginx -- nginx -T`
- **Affected resource status:** *(Output of `kubectl describe` or `-o yaml` for the relevant `GatewayClass`, `Gateway`, `Route`, or NGINX Gateway Fabric CRDs)*

**Additional context**
Add any other context, screenshots, or log files about the problem here.
