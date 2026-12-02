40-nested() {
    # Nested modules under example/ (such as example/toxin) are skipped by
    # the root module's go build/vet/test, so check each one on its own.
    local mod dir
    for mod in example/*/go.mod; do
        [ -e "$mod" ] || continue
        dir="${mod%/go.mod}"
        info "building and vetting nested module $dir"
        (cd "$dir" && go build -o /dev/null ./... && go vet ./...) || return "$(fail "nested module $dir failed to build or vet")"
    done
}
