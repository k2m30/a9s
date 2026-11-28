// SPDX-License-Identifier: GPL-3.0-or-later OR LicenseRef-Commercial

package aws

import "github.com/k2m30/a9s/v3/core/domain"

const (
	CodeTGHealthUnhealthy    domain.FindingCode = "tg_health.state.unhealthy"
	CodeTGHealthDraining     domain.FindingCode = "tg_health.state.draining"
	CodeTGHealthUnavailable  domain.FindingCode = "tg_health.state.unavailable"
	CodeTGHealthInitial      domain.FindingCode = "tg_health.state.initial"
	CodeTGHealthUnused       domain.FindingCode = "tg_health.state.unused"
	CodeTGHealthUnrecognised domain.FindingCode = "tg_health.state.unrecognised"
)
