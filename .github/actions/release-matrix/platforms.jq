# Only macOS cross builds need a compiler container.
def toolchain:
  if .cc == null then .
  elif env.DARWIN_RUNNER != "" then {runner: env.DARWIN_RUNNER}
  else . + {container: "ghcr.io/agoodkind/darwin-cross-ccache:darwin-cross-v1.27.3-4.1"}
  end;

def module_suffix:
  env.WORKING_DIRECTORY | gsub("[^A-Za-z0-9]+"; "-") | ltrimstr("-") | rtrimstr("-") |
  if . == "" then "" else "-" + . end;

def target($platform):
  .[$platform] // error("unsupported platform: " + $platform) |
  toolchain + {module_suffix: module_suffix} |
  ($platform | split("/")) as [$goos, $goarch] |
  {goos: $goos, goarch: $goarch, cc: "", cxx: "", container: ""} + .;

[ (env.PLATFORMS | scan("\\S+")) as $platform | target($platform) ] as $rows |
if $rows == [] then error("release needs at least one platform")
else "matrix=" + ({include: $rows} | tojson) end
