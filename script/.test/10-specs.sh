10-specs() {
    if ! command -v yass >/dev/null 2>&1; then
        return "$(fail "yass is not installed (script/bootstrap installs it via mise)")"
    fi
    info "running yass validate"
    yass validate
    info "running yass lint"
    yass lint
}
