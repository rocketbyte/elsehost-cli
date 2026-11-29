## 1. Manifest and runtime

- [x] 1.1 `environments` on processes and script services, validated against the declared environments
- [x] 1.2 Add the chosen environment's arguments when commands start
- [x] 1.3 Warn before starting when chosen apps lack the environment

## 2. Detection

- [x] 2.1 Nx serve target configurations become `--configuration=<name>`
- [x] 2.2 Vite mode files become `--mode=<mode>` under common names

## 3. Surfaces

- [x] 3.1 `offload select` and JSON show what each app supports
- [x] 3.2 The desktop app marks apps without the environment and shows their arguments
- [x] 3.3 The configuration agent follows Nx's model; docs

## 4. Verification

- [x] 4.1 Unit tests; a run on a server in an environment one app lacks
