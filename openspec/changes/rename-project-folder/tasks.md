## 1. Runtime

- [x] 1.1 New project files are elsehost.yaml; the lookup order is elsehost.yaml, elsehost.yml, offload.yml, offload.yaml
- [x] 1.2 Generated paths follow the project's folder (stack.UseDir)
- [x] 1.3 .offload is renamed to .elsehost when the project isn't running
- [x] 1.4 The server moves home and bin into .elsehost before the first sync; sync ignores .offload
- [x] 1.5 Text and docs say elsehost.yaml and .elsehost
- [x] 1.6 Tests for the folder choice and the server step

## 2. Elsehost (desktop)

- [ ] 2.1 New project file name elsehost.yaml
- [ ] 2.2 Activity log and file watching use .elsehost, or .offload until it's renamed

## 3. Verification

- [ ] 3.1 Unit tests in both repositories
- [x] 3.2 A stopped project with .offload is renamed and starts, with its server caches kept
- [x] 3.3 A project running from .offload is stopped, then renamed
