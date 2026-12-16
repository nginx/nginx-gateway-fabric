# Mapping Gateway API Resources to NGINX Contexts

This document shows how NGINX Gateway Fabric maps Gateway API resources to NGINX contexts. Below are the three types of possible mappings (simplified for brevity):

**A. Distinct Hostnames**

![map-a](/docs/images/mapping/mapping-a.png)

When each HTTPRoute attached to a Gateway has a distinct set of hostnames, NGINX Gateway Fabric will generate a server block for each hostname. All the locations contained in the server block belong to a single HTTPRoute.
In this scenario, each server block is "owned" by a single HTTPRoute.

> Note: This mapping only applies to "Exact" path matches. Some "PathPrefix" path matches will generate an additional location block to handle prefix matching.

**B. Same Hostname**

![map-b](/docs/images/mapping/mapping-b.png)

When HTTPRoutes attached to a Gateway specify the same hostname, NGINX Gateway Fabric generates a single server block containing the locations from all HTTPRoutes that specify the server's hostname.
In this scenario, the HTTPRoutes share "ownership" of the server block.

**C. Request Matching**

When HTTPRoutes attached to a Gateway specify the same hostname _and_ path, or a route rule matches on the method, headers or query parameters, NGINX Gateway Fabric generates a single server block and a single (external) location for that path. The routing decision is made natively by NGINX with [predicate locations](https://nginx.org/en/docs/http/ngx_http_core_module.html#location) and `map` blocks:

- Each condition of a match (method, header, query parameter) becomes a `map` in the `http` context that evaluates to `1` when the condition holds. A final `map` ANDs them into one predicate variable per match, named `$ngf_match_<server>_<pathRule>_<matchRule>`.
- The external location holds one nested `location $ngf_match_... { }` per match, in match precedence order. NGINX selects the first nested location whose variable is set, and that location proxies to the route's backends. A match on the path only uses `$ngf_true`, which is always set (unless the server has regular expression paths, in which case a guarded variable is used, as described below). If no nested location is selected, the external location returns `404`.
- An exact (`=`) location cannot hold nested locations, so it rewrites to an internal `^~ /_ngf-internal-exact-...` holder location that holds them instead.
- On a server that has regular expression paths, the predicates nested in prefix locations also require that no regular expression location matches the URI, so that regular expression locations keep their precedence over prefix locations.

```nginx
map $request_method $ngf_match_0_0_0_method {
    "~^GET$" 1;
}

map "$ngf_match_0_0_0_method" $ngf_match_0_0_0 {
    "1" 1;
}

server {
    server_name cafe.example.com;

    location /coffee {
        location $ngf_match_0_0_0 {
            proxy_pass http://coffee-v1;
        }
        location $ngf_true {
            proxy_pass http://coffee-v2;
        }
        return 404;
    }
}
```

In this scenario, the HTTPRoutes share "ownership" of the server block and the external location block.
