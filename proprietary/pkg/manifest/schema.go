// Copyright (c) 2026 RotByte SRL. All rights reserved.
// Proprietary and confidential. See proprietary/LICENSE.

package manifest

import _ "embed"

// Schema is the JSON Schema of offload.yml, for editors and agents. Offload's
// own validation is stricter (for example, it checks that paths stay in the
// project and that dependencies exist), and it's what decides.
//
//go:embed schema.json
var Schema []byte
