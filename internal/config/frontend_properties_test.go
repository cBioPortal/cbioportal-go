package config

import "testing"

func TestGenericAssayDisplayText(t *testing.T) {
	cfg := FrontendConfig("/", map[string]string{"generic_assay_display_text": "Treatment"}, true)
	if cfg["generic_assay_display_text"] != "Treatment" {
		t.Errorf("generic_assay_display_text = %v", cfg["generic_assay_display_text"])
	}
	if v, ok := FrontendConfig("/", nil, true)["generic_assay_display_text"]; !ok || v != nil {
		t.Errorf("unset generic_assay_display_text = %v (present %v), want null", v, ok)
	}
}

func TestOncoKBTokenDefined(t *testing.T) {
	t.Setenv("ONCOKB_TOKEN", "")
	if cfg := FrontendConfig("/", nil, true); cfg["oncoKbTokenDefined"] != false {
		t.Errorf("no token: oncoKbTokenDefined = %v", cfg["oncoKbTokenDefined"])
	}
	if cfg := FrontendConfig("/", map[string]string{"oncokb.token": "abc"}, true); cfg["oncoKbTokenDefined"] != true {
		t.Errorf("property: oncoKbTokenDefined = %v", cfg["oncoKbTokenDefined"])
	}
	t.Setenv("ONCOKB_TOKEN", "from-env")
	if cfg := FrontendConfig("/", nil, true); cfg["oncoKbTokenDefined"] != true {
		t.Errorf("environment: oncoKbTokenDefined = %v", cfg["oncoKbTokenDefined"])
	}
	if got := OncoKBToken(map[string]string{"oncokb.token": "prop"}); got != "from-env" {
		t.Errorf("OncoKBToken = %q, want the environment's", got)
	}
}

func TestSkinHideDownloadControls(t *testing.T) {
	for in, want := range map[string]string{"true": "hide", "FALSE": "show", "data": "data", "hide": "hide"} {
		cfg := FrontendConfig("/", map[string]string{"skin.hide_download_controls": in}, true)
		if cfg["skin_hide_download_controls"] != want {
			t.Errorf("%s: skin_hide_download_controls = %v, want %q", in, cfg["skin_hide_download_controls"], want)
		}
	}
	if cfg := FrontendConfig("/", nil, true); cfg["skin_hide_download_controls"] != "show" {
		t.Errorf("default skin_hide_download_controls = %v", cfg["skin_hide_download_controls"])
	}
}

// The MSK whole-slide viewer properties are not frontend properties, even
// when set in application.properties.
func TestNoMskWholeSlideViewerProperties(t *testing.T) {
	cfg := FrontendConfig("/", map[string]string{
		"msk.whole.slide.viewer.secret.key":        "secret",
		"skin.patientview.show_mskcc_slide_viewer": "true",
	}, true)
	for _, key := range []string{"mskWholeSlideViewerToken", "skin_patientview_show_mskcc_slide_viewer"} {
		if v, ok := cfg[key]; ok {
			t.Errorf("%s = %v, want absent", key, v)
		}
	}
}

// oql_wizard.enabled reaches the frontend as oql_wizard_enabled, and the
// query page's OQL wizard stays hidden unless the portal turns it on.
func TestOQLWizardEnabled(t *testing.T) {
	if cfg := FrontendConfig("/", nil, true); cfg["oql_wizard_enabled"] != false {
		t.Errorf("default oql_wizard_enabled = %v, want false", cfg["oql_wizard_enabled"])
	}
	cfg := FrontendConfig("/", map[string]string{"oql_wizard.enabled": "true"}, true)
	if cfg["oql_wizard_enabled"] != true {
		t.Errorf("oql_wizard_enabled = %v, want true", cfg["oql_wizard_enabled"])
	}
}

// chat.sidebar.enabled reaches the frontend as chat_sidebar_enabled, and the
// chat sidebar stays off unless the portal turns it on.
func TestChatSidebarEnabled(t *testing.T) {
	if cfg := FrontendConfig("/", nil, true); cfg["chat_sidebar_enabled"] != false {
		t.Errorf("default chat_sidebar_enabled = %v, want false", cfg["chat_sidebar_enabled"])
	}
	cfg := FrontendConfig("/", map[string]string{"chat.sidebar.enabled": "true"}, true)
	if cfg["chat_sidebar_enabled"] != true {
		t.Errorf("chat_sidebar_enabled = %v, want true", cfg["chat_sidebar_enabled"])
	}
}
