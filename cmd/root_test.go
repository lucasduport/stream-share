/*
 * stream-share is a project to efficiently share the use of an IPTV service.
 * Copyright (C) 2025  Lucas Duport
 *
 * This program is free software: you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation, either version 3 of the License, or
 * (at your option) any later version.
 *
 * This program is distributed in the hope that it will be useful,
 * but WITHOUT ANY WARRANTY; without even the implied warranty of
 * MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the
 * GNU General Public License for more details.
 *
 * You should have received a copy of the GNU General Public License
 * along with this program.  If not, see <https://www.gnu.org/licenses/>.
 */

package cmd

import (
	"strings"
	"testing"

	"github.com/spf13/viper"
)

// TestAuthFlagsHaveNoDefaults pins the root cause of the old silent
// fallback: the auth-user/auth-password flags must not carry the known
// usertest/passwordtest defaults (or any default), so an unset or empty
// environment variable yields an empty credential that startup validation
// (config.ValidateAuth) refuses instead of silently authenticating with
// publicly known credentials.
func TestAuthFlagsHaveNoDefaults(t *testing.T) {
	for _, name := range []string{"auth-user", "auth-password"} {
		f := rootCmd.Flags().Lookup(name)
		if f == nil {
			t.Fatalf("flag %q is not registered", name)
		}
		if f.DefValue != "" {
			t.Errorf("flag %q has default %q; want empty so missing credentials fail closed at startup", name, f.DefValue)
		}
	}
}

// TestEmptyAuthEnvVarsDoNotFallBackToDefaults verifies the configuration
// load path end to end at the viper level: with AUTH_USER/AUTH_PASSWORD set
// to empty strings in the environment, the resolved values stay empty (they
// must not resurrect the removed flag defaults), which ValidateAuth then
// rejects at startup.
func TestEmptyAuthEnvVarsDoNotFallBackToDefaults(t *testing.T) {
	// Isolated viper instance mirroring initConfig's env wiring, so the
	// test does not mutate the package-global viper.
	v := viper.New()
	v.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	if err := v.BindPFlags(rootCmd.Flags()); err != nil {
		t.Fatalf("binding flags: %v", err)
	}
	t.Setenv("AUTH_USER", "")
	t.Setenv("AUTH_PASSWORD", "")
	v.AutomaticEnv()

	if got := v.GetString("auth-user"); got != "" {
		t.Errorf("auth-user resolves to %q with AUTH_USER empty; want empty (no fallback to defaults)", got)
	}
	if got := v.GetString("auth-password"); got != "" {
		t.Errorf("auth-password resolves to %q with AUTH_PASSWORD empty; want empty (no fallback to defaults)", got)
	}
}
