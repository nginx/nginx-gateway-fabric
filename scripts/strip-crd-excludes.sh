#!/bin/bash

# This script strips leaked <gateway:...> tags from CRD descriptions.
# Gateway API embeds pseudo-markers and tagged description blocks in its Go doc
# comments; controller-gen copies them verbatim into OpenAPI descriptions.

set -e

CRD_DIR="${1:-config/crd/bases}"

echo "Stripping <gateway:...> tags from CRD files in ${CRD_DIR}"

for file in "${CRD_DIR}"/*.yaml; do
    if [ -f "$file" ]; then
        awk '
        /<gateway:util:excludeFromCRD>/ { skip=1; next }
        /<\/gateway:util:excludeFromCRD>/ { skip=0; next }
        skip { next }
        /<gateway:[^>]*>/ { next }
        /<\/gateway:[^>]*>/ { next }
        { print }
        ' "$file" >"$file.tmp" && mv "$file.tmp" "$file"

        echo "  Processed: $file"
    fi
done

echo "Done!"
