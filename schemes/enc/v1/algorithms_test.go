/*
Copyright 2023 The Dapr Authors
Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at
    http://www.apache.org/licenses/LICENSE-2.0
Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package v1

import (
	"encoding/json"
	"testing"
)

func TestKeyAlgorithmValidate(t *testing.T) {
	tests := []struct {
		name    string
		a       KeyAlgorithm
		want    KeyAlgorithm
		wantErr bool
	}{
		{name: string(KeyAlgorithmAES256KW), a: KeyAlgorithmAES256KW, want: KeyAlgorithmAES256KW},
		{name: string(KeyAlgorithmAES) + " alias", a: KeyAlgorithmAES, want: KeyAlgorithmAES256KW},
		{name: string(KeyAlgorithmAES128CBC), a: KeyAlgorithmAES128CBC, want: KeyAlgorithmAES128CBC},
		{name: string(KeyAlgorithmAES128CBCAlias) + " alias", a: KeyAlgorithmAES128CBCAlias, want: KeyAlgorithmAES128CBC},
		{name: string(KeyAlgorithmAES192CBC), a: KeyAlgorithmAES192CBC, want: KeyAlgorithmAES192CBC},
		{name: string(KeyAlgorithmAES192CBCAlias) + " alias", a: KeyAlgorithmAES192CBCAlias, want: KeyAlgorithmAES192CBC},
		{name: string(KeyAlgorithmAES256CBC), a: KeyAlgorithmAES256CBC, want: KeyAlgorithmAES256CBC},
		{name: string(KeyAlgorithmAES256CBCAlias) + " alias", a: KeyAlgorithmAES256CBCAlias, want: KeyAlgorithmAES256CBC},
		{name: string(KeyAlgorithmRSAOAEP256), a: KeyAlgorithmRSAOAEP256, want: KeyAlgorithmRSAOAEP256},
		{name: string(KeyAlgorithmRSA) + " alias", a: KeyAlgorithmRSA, want: KeyAlgorithmRSAOAEP256},
		{name: string(KeyAlgorithmMLKEM768X25519), a: KeyAlgorithmMLKEM768X25519, want: KeyAlgorithmMLKEM768X25519},
		{name: string(KeyAlgorithmMLKEM1024P384), a: KeyAlgorithmMLKEM1024P384, want: KeyAlgorithmMLKEM1024P384},
		{name: "invalid algorithm", a: "foo", wantErr: true},
		{name: "empty algorithm", a: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := tt.a.Validate()
			if tt.wantErr {
				if err == nil {
					t.Errorf("KeyAlgorithm.Validate() error = %v, wantErr %v", err, tt.wantErr)
				}

				return
			} else if err != nil {
				t.Errorf("KeyAlgorithm.Validate() error = %v, wantErr %v", err, tt.wantErr)
			}

			if got != tt.want {
				t.Errorf("KeyAlgorithm.Validate() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestKeyAlgorithmMarshalJSON(t *testing.T) {
	tests := []struct {
		name    string
		a       KeyAlgorithm
		want    string
		wantErr bool
	}{
		{name: string(KeyAlgorithmAES256KW), a: KeyAlgorithmAES256KW, want: "1"},
		{name: string(KeyAlgorithmAES) + " alias", a: KeyAlgorithmAES, want: "1"},
		{name: string(KeyAlgorithmAES128CBC), a: KeyAlgorithmAES128CBC, want: "2"},
		{name: string(KeyAlgorithmAES128CBCAlias) + " alias", a: KeyAlgorithmAES128CBCAlias, want: "2"},
		{name: string(KeyAlgorithmAES192CBC), a: KeyAlgorithmAES192CBC, want: "3"},
		{name: string(KeyAlgorithmAES192CBCAlias) + " alias", a: KeyAlgorithmAES192CBCAlias, want: "3"},
		{name: string(KeyAlgorithmAES256CBC), a: KeyAlgorithmAES256CBC, want: "4"},
		{name: string(KeyAlgorithmAES256CBCAlias) + " alias", a: KeyAlgorithmAES256CBCAlias, want: "4"},
		{name: string(KeyAlgorithmRSAOAEP256), a: KeyAlgorithmRSAOAEP256, want: "5"},
		{name: string(KeyAlgorithmRSA) + " alias", a: KeyAlgorithmRSA, want: "5"},
		{name: string(KeyAlgorithmMLKEM768X25519), a: KeyAlgorithmMLKEM768X25519, want: "6"},
		{name: string(KeyAlgorithmMLKEM1024P384), a: KeyAlgorithmMLKEM1024P384, want: "7"},
		{name: "invalid algorithm", a: "foo", want: "0"},
		{name: "empty algorithm", a: "", want: "0"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := json.Marshal(tt.a)
			if (err != nil) != tt.wantErr {
				t.Errorf("KeyAlgorithm.MarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
				return
			}

			if string(got) != tt.want {
				t.Errorf("KeyAlgorithm.MarshalJSON() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestKeyAlgorithmUnmarshalJSON(t *testing.T) {
	tests := []struct {
		name    string
		message string
		want    KeyAlgorithm
		wantErr bool
	}{
		{name: string(KeyAlgorithmAES256KW), message: "1", want: KeyAlgorithmAES256KW},
		{name: string(KeyAlgorithmAES128CBC), message: "2", want: KeyAlgorithmAES128CBC},
		{name: string(KeyAlgorithmAES192CBC), message: "3", want: KeyAlgorithmAES192CBC},
		{name: string(KeyAlgorithmAES256CBC), message: "4", want: KeyAlgorithmAES256CBC},
		{name: string(KeyAlgorithmRSAOAEP256), message: "5", want: KeyAlgorithmRSAOAEP256},
		{name: string(KeyAlgorithmMLKEM768X25519), message: "6", want: KeyAlgorithmMLKEM768X25519},
		{name: string(KeyAlgorithmMLKEM1024P384), message: "7", want: KeyAlgorithmMLKEM1024P384},
		{name: "invalid ID", message: "99", wantErr: true},
		{name: "empty", message: "", wantErr: true},
		{name: "JSON null", message: "null", wantErr: true},
		{name: "JSON string", message: `"AES"`, wantErr: true},
		{name: "JSON object", message: `{"foo":1}`, wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var a KeyAlgorithm

			err := json.Unmarshal([]byte(tt.message), &a)
			if (err != nil) != tt.wantErr {
				t.Errorf("KeyAlgorithm.UnmarshalJSON() error = %v, wantErr %v", err, tt.wantErr)
			}

			if a != tt.want {
				t.Errorf("KeyAlgorithm.UnmarshalJSON() = %v, want %v", a, tt.want)
			}
		})
	}
}
