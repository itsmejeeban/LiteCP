package main

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

const phpCustomEnvPrefix = "custom_env."
const phpSensitiveEnvPrefix = "sensitive_env."

var phpCustomEnvName = regexp.MustCompile("^[A-Za-z_][A-Za-z0-9_]{0,63}$")
var phpEncryptedEnvValue = regexp.MustCompile("^[A-Za-z0-9_-]{38,1000}$")

type phpCustomEnvironmentVariable struct {
	Name      string  `json:"name"`
	Value     *string `json:"value,omitempty"`
	Sensitive bool    `json:"sensitive,omitempty"`
	Protected bool    `json:"protected,omitempty"`
}

func phpCustomEnvironmentKey(key string) (name string, sensitive, ok bool) {
	key = strings.TrimPrefix(key, phpHostingWorkerPrefix)
	if name, ok := strings.CutPrefix(key, phpCustomEnvPrefix); ok {
		return name, false, true
	}
	name, ok = strings.CutPrefix(key, phpSensitiveEnvPrefix)
	return name, ok, ok
}

func validPHPCustomEnvironmentName(name string) bool {
	if !phpCustomEnvName.MatchString(name) {
		return false
	}
	upper := strings.ToUpper(name)
	if slices.Contains(phpWorkerEnvironmentNames, upper) {
		return false
	}
	// The worker editor accepts application variables. Runtime configuration,
	// loader, shell startup and FastCGI namespaces remain managed by the host.
	for _, prefix := range []string{"LD_", "DYLD_", "PHP", "FCGI", "HTTP_", "LITECP_", "BASH", "PYTHON", "PERL", "RUBY", "GCONV", "NODE_"} {
		if strings.HasPrefix(upper, prefix) {
			return false
		}
	}
	return !slices.Contains([]string{"ENV", "SHELLOPTS", "IFS", "USER", "LOGNAME", "SHELL", "XDG_CONFIG_HOME", "OPENSSL_CONF", "SSL_CERT_FILE", "SSL_CERT_DIR"}, upper)
}

func validPHPCustomEnvironmentValue(value string) bool {
	if len(value) == 0 || len(value) > 512 || !utf8.ValidString(value) || strings.ContainsAny(value, "$\"\\") {
		return false
	}
	for _, character := range value {
		if unicode.IsControl(character) {
			return false
		}
	}
	return true
}

func phpCustomEnvironment(settings map[string]string, hosting bool) []phpCustomEnvironmentVariable {
	out := make([]phpCustomEnvironmentVariable, 0)
	for key, value := range settings {
		name, sensitive, ok := phpCustomEnvironmentKey(key)
		tenant := strings.HasPrefix(key, phpHostingWorkerPrefix)
		if !ok || (!hosting && tenant) {
			continue
		}
		if tenant && phpOwnerCustomVariable(settings, name) {
			continue
		}
		entry := phpCustomEnvironmentVariable{Name: name, Sensitive: sensitive, Protected: hosting && !tenant}
		if !sensitive {
			entry.Value = &value
		}
		out = append(out, entry)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func phpOwnerCustomVariable(settings map[string]string, name string) bool {
	return settings[phpCustomEnvPrefix+name] != "" || settings[phpSensitiveEnvPrefix+name] != ""
}

func (s *System) updatePHPCustomEnvironment(settings, existing map[string]string, input []phpCustomEnvironmentVariable, hosting bool) error {
	if len(input) > 12 {
		return errors.New("Use up to 12 custom worker variables.")
	}
	prefix := ""
	if hosting {
		prefix = phpHostingWorkerPrefix
	}
	seen := make(map[string]bool, len(input))
	for key := range settings {
		name, _, custom := phpCustomEnvironmentKey(key)
		tenant := strings.HasPrefix(key, phpHostingWorkerPrefix)
		if custom && tenant == hosting && !(hosting && phpOwnerCustomVariable(existing, name)) {
			delete(settings, key)
		}
	}
	for _, variable := range input {
		name := variable.Name
		if !validPHPCustomEnvironmentName(name) || seen[name] || variable.Protected {
			return errors.New("Use unique, permitted custom variable names.")
		}
		seen[name] = true
		if hosting && phpOwnerCustomVariable(existing, name) {
			return errors.New("A custom variable is protected by the panel administrator.")
		}
		key := prefix + phpCustomEnvPrefix + name
		if variable.Sensitive {
			key = prefix + phpSensitiveEnvPrefix + name
			if variable.Value == nil {
				if value := existing[key]; value != "" {
					settings[key] = value
					continue
				}
			}
		}
		if variable.Value == nil || !validPHPCustomEnvironmentValue(*variable.Value) {
			return errors.New("Invalid custom worker value. Use a nonempty literal without controls, quotes, dollar signs or backslashes.")
		}
		value := *variable.Value
		if variable.Sensitive {
			if prior := existing[key]; prior != "" {
				if previous, err := s.DecryptSecret(prior); err == nil && previous == value {
					settings[key] = prior
					continue
				}
			}
			cipher, err := s.EncryptSecret(value)
			if err != nil {
				return errors.New("Could not protect the sensitive worker value.")
			}
			value = cipher
		}
		settings[key] = value
	}
	return nil
}

func (s *System) materializePHPCustomEnvironment(settings map[string]string) (map[string]string, error) {
	var result map[string]string
	for key, cipher := range settings {
		name, sensitive, ok := phpCustomEnvironmentKey(key)
		if !ok || !sensitive {
			continue
		}
		value, err := s.DecryptSecret(cipher)
		if err != nil || !validPHPCustomEnvironmentValue(value) {
			return nil, errors.New("A protected PHP worker variable could not be loaded.")
		}
		if result == nil {
			result = maps.Clone(settings)
		}
		delete(result, key)
		prefix := ""
		if strings.HasPrefix(key, phpHostingWorkerPrefix) {
			prefix = phpHostingWorkerPrefix
		}
		result[prefix+phpCustomEnvPrefix+name] = value
	}
	if result == nil {
		return settings, nil
	}
	return result, nil
}
