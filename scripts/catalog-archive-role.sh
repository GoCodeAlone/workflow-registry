# Shared role contracts for catalogs with multiple archive families in one release.
# Source this file; no network, filesystem changes, or executable selection.
catalog_archive_role() {
  artifact=""
  role_repository=""
  operating_systems='[]'
  download_count=0
  strict_history=false
  case "$1" in
    github)
      artifact="workflow-plugin-github"
      role_repository="workflow-plugin-github"
      operating_systems='["darwin", "linux", "windows"]'
      download_count=6
      strict_history=true
      ;;
    workflow-plugin-migrations)
      artifact="workflow-plugin-migrations"
      role_repository="workflow-plugin-migrations"
      operating_systems='["darwin", "linux", "windows"]'
      download_count=6
      ;;
    workflow-plugin-atlas-migrate)
      artifact="workflow-plugin-atlas-migrate"
      role_repository="workflow-plugin-migrations"
      operating_systems='["darwin", "linux"]'
      download_count=4
      ;;
  esac
}
