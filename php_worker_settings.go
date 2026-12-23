package main

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
)

const phpWorkerEnvPrefix = "env."
const phpWorkerDisabledFunctions = "disable_functions"
const phpHostingWorkerPrefix = "hosting."

var phpWorkerEnvironmentNames = []string{"APP_ENV", "HOME", "LANG", "LC_ALL", "LC_CTYPE", "PATH", "TMPDIR", "TZ"}
var phpSubprocessFunctions = []string{"exec", "passthru", "pcntl_exec", "popen", "proc_open", "shell_exec", "system"}

// The accepted values are literals. In particular, PHP-FPM expands both
// process environment references and its pool name when values contain '$'.
var phpWorkerLiteral = regexp.MustCompile("^[A-Za-z0-9_./:+@-]{1,512}$")
var phpWorkerLocale = regexp.MustCompile("^[A-Za-z0-9_.@-]{1,64}$")

type phpWorkerSettingsInput struct {
	CustomEnvironment *[]phpCustomEnvironmentVariable `json:"customEnvironment,omitempty"`
	Environment       map[string]string               `json:"environment"`
	DisabledFunctions []string                        `json:"disabledFunctions"`
}

type phpWorkerSettingsView struct {
	phpWorkerSettingsInput
	ClearEnvironment         bool              `json:"clearEnvironment"`
	EnvironmentNames         []string          `json:"environmentNames"`
	SubprocessFunctions      []string          `json:"subprocessFunctions"`
	OwnerEnvironment         map[string]string `json:"ownerEnvironment,omitempty"`
	OwnerDisabledFunctions   []string          `json:"ownerDisabledFunctions,omitempty"`
	RuntimeDisabledFunctions []string          `json:"runtimeDisabledFunctions"`
}

func isPHPWorkerSetting(key string) bool {
	key = strings.TrimPrefix(key, phpHostingWorkerPrefix)
	_, _, custom := phpCustomEnvironmentKey(key)
	return custom || strings.HasPrefix(key, phpWorkerEnvPrefix) || key == phpWorkerDisabledFunctions
}

func phpINISettings(settings map[string]string) map[string]string {
	for key := range settings {
		if isPHPWorkerSetting(key) {
			filtered := make(map[string]string, len(settings)-1)
			for name, value := range settings {
				if !isPHPWorkerSetting(name) {
					filtered[name] = value
				}
			}
			return filtered
		}
	}
	return settings
}

func phpWorkerSettingsForSite(settings map[string]string, runtimeDisabled []string, hosting bool) phpWorkerSettingsView {
	view := phpWorkerSettingsView{
		phpWorkerSettingsInput:   phpWorkerSettingsInput{Environment: map[string]string{}, DisabledFunctions: []string{}},
		ClearEnvironment:         true,
		EnvironmentNames:         phpWorkerEnvironmentNames,
		SubprocessFunctions:      phpSubprocessFunctions,
		RuntimeDisabledFunctions: runtimeDisabled,
	}
	custom := phpCustomEnvironment(settings, hosting)
	view.CustomEnvironment = &custom
	prefix := ""
	if hosting {
		prefix = phpHostingWorkerPrefix
		view.OwnerEnvironment = map[string]string{}
		if disabled := settings[phpWorkerDisabledFunctions]; disabled != "" {
			view.OwnerDisabledFunctions = strings.Split(disabled, ",")
		}
	}
	for _, name := range phpWorkerEnvironmentNames {
		key := phpWorkerEnvPrefix + name
		if hosting && settings[key] != "" {
			view.OwnerEnvironment[name] = settings[key]
			continue
		}
		if value := settings[prefix+key]; value != "" {
			view.Environment[name] = value
		}
	}
	if disabled := settings[prefix+phpWorkerDisabledFunctions]; disabled != "" {
		view.DisabledFunctions = strings.Split(disabled, ",")
	}
	return view
}

func mergePHPWorkerSettings(settings, existing map[string]string, input *phpWorkerSettingsInput, hostingHome string) error {
	for key := range settings {
		if isPHPWorkerSetting(key) {
			return fmt.Errorf("set worker options using the PHP-FPM worker fields")
		}
	}
	prefix := ""
	if hostingHome != "" {
		prefix = phpHostingWorkerPrefix
	}
	for key, value := range existing {
		tenant := strings.HasPrefix(key, phpHostingWorkerPrefix)
		if !isPHPWorkerSetting(key) {
			continue
		}
		ownerKey, _ := strings.CutPrefix(key, phpHostingWorkerPrefix)
		ownerVariable := tenant && strings.HasPrefix(ownerKey, phpWorkerEnvPrefix) && existing[ownerKey] != ""
		_, _, custom := phpCustomEnvironmentKey(key)
		if input == nil || custom || tenant != (hostingHome != "") || ownerVariable {
			settings[key] = value
		}
	}
	if input == nil {
		return nil
	}
	if len(input.Environment) > len(phpWorkerEnvironmentNames) || len(input.DisabledFunctions) > len(phpSubprocessFunctions) {
		return fmt.Errorf("too many PHP-FPM worker settings")
	}
	for name, value := range input.Environment {
		if !slices.Contains(phpWorkerEnvironmentNames, name) {
			return fmt.Errorf("unsupported PHP-FPM environment variable")
		}
		key := phpWorkerEnvPrefix + name
		if hostingHome != "" {
			if existing[key] != "" {
				return fmt.Errorf("%s is set by the panel administrator", name)
			}
			if err := validateHostingWorkerPath(hostingHome, name, value); err != nil {
				return err
			}
		}
		if value != "" {
			settings[prefix+key] = value
		}
	}
	if len(input.DisabledFunctions) != 0 {
		if err := validatePHPSubprocessFunctions(input.DisabledFunctions); err != nil {
			return err
		}
		functions := slices.Clone(input.DisabledFunctions)
		slices.Sort(functions)
		settings[prefix+phpWorkerDisabledFunctions] = strings.Join(functions, ",")
	}
	return nil
}

func validateHostingWorkerPath(home, name, value string) error {
	if value == "" || (name != "HOME" && name != "TMPDIR" && name != "PATH") {
		return nil
	}
	for _, directory := range strings.Split(value, ":") {
		switch {
		case directory == home || strings.HasPrefix(directory, home+"/"):
		case name == "PATH" && slices.Contains([]string{"/bin", "/usr/bin", "/usr/local/bin"}, directory):
		default:
			return fmt.Errorf("%s must use directories inside your website home or standard executable directories for PATH", name)
		}
	}
	return nil
}

func effectivePHPWorkerSettings(settings map[string]string) map[string]string {
	result := make(map[string]string, len(settings))
	for key, value := range settings {
		name, sensitive, custom := phpCustomEnvironmentKey(key)
		tenant := strings.HasPrefix(key, phpHostingWorkerPrefix)
		if custom {
			if !sensitive && (!tenant || !phpOwnerCustomVariable(settings, name)) {
				result[phpWorkerEnvPrefix+name] = value
			}
		} else if !tenant {
			result[key] = value
		}
	}
	for _, name := range phpWorkerEnvironmentNames {
		key := phpWorkerEnvPrefix + name
		if value := settings[phpHostingWorkerPrefix+key]; result[key] == "" && value != "" {
			result[key] = value
		}
	}
	disabled := runtimePHPSubprocessRestrictions(settings[phpWorkerDisabledFunctions] + "," + settings[phpHostingWorkerPrefix+phpWorkerDisabledFunctions])
	if len(disabled) != 0 {
		result[phpWorkerDisabledFunctions] = strings.Join(disabled, ",")
	}
	return result
}

func validatePHPWorkerSetting(key, value string) error {
	if name, sensitive, custom := phpCustomEnvironmentKey(key); custom {
		if validPHPCustomEnvironmentName(name) && (sensitive && phpEncryptedEnvValue.MatchString(value) || !sensitive && validPHPCustomEnvironmentValue(value)) {
			return nil
		}
		return fmt.Errorf("invalid custom PHP worker variable")
	}
	key = strings.TrimPrefix(key, phpHostingWorkerPrefix)
	if key == phpWorkerDisabledFunctions {
		return validatePHPSubprocessFunctions(strings.Split(value, ","))
	}
	name := strings.TrimPrefix(key, phpWorkerEnvPrefix)
	if !slices.Contains(phpWorkerEnvironmentNames, name) {
		return fmt.Errorf("unsupported PHP-FPM environment variable")
	}
	if !phpWorkerLiteral.MatchString(value) {
		return fmt.Errorf("invalid literal value for PHP-FPM environment variable %s", name)
	}
	switch name {
	case "PATH", "HOME", "TMPDIR":
		directories := []string{value}
		if name == "PATH" {
			directories = strings.Split(value, ":")
		}
		for _, directory := range directories {
			if !path.IsAbs(directory) || directory == "/" || path.Clean(directory) != directory || strings.ContainsAny(directory, ":@") {
				return fmt.Errorf("%s must use absolute directory paths without dot components", name)
			}
		}
	case "TZ":
		if _, err := time.LoadLocation(value); err != nil {
			return fmt.Errorf("TZ must be a valid time zone")
		}
	default:
		if !phpWorkerLocale.MatchString(value) {
			return fmt.Errorf("invalid value for PHP-FPM environment variable %s", name)
		}
	}
	return nil
}

func validatePHPSubprocessFunctions(functions []string) error {
	if len(functions) > len(phpSubprocessFunctions) {
		return fmt.Errorf("too many PHP subprocess functions")
	}
	seen := make(map[string]bool, len(functions))
	for _, name := range functions {
		if !slices.Contains(phpSubprocessFunctions, name) || seen[name] {
			return fmt.Errorf("select each supported subprocess function at most once")
		}
		seen[name] = true
	}
	return nil
}

func runtimePHPSubprocessRestrictions(value string) []string {
	disabled := []string{}
	inherited := strings.Split(strings.ToLower(value), ",")
	for _, function := range phpSubprocessFunctions {
		for _, entry := range inherited {
			if strings.TrimSpace(entry) == function {
				disabled = append(disabled, function)
				break
			}
		}
	}
	return disabled
}
