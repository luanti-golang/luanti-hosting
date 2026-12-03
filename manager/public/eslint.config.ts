import globals from "globals";
import pluginVue from "eslint-plugin-vue";
import stylistic from "@stylistic/eslint-plugin";
import { defineConfigWithVueTs, vueTsConfigs } from "@vue/eslint-config-typescript";

export default defineConfigWithVueTs(
	{
		ignores: ["dist/**", "node_modules/**"]
	},
	// "essential" is the correctness set; "recommended" adds template layout rules
	// that do not match the hand-written templates
	pluginVue.configs["flat/essential"],
	vueTsConfigs.recommended,
	{
		files: ["src/**/*.{ts,vue}"],
		languageOptions: {
			globals: globals.browser
		}
	},
	{
		files: ["*.config.ts"],
		languageOptions: {
			globals: globals.node
		}
	},
	{
		plugins: {
			"@stylistic": stylistic
		},
		rules: {
			// the existing style: tabs, double quotes, semicolons
			"@stylistic/indent": ["error", "tab"],
			"@stylistic/quotes": ["error", "double", { avoidEscape: true }],
			"@stylistic/semi": ["error", "always"],
			"vue/html-indent": ["error", "tab"],
			// the pages are named after what they show: Login, Nodes, Start
			"vue/multi-word-component-names": "off"
		}
	}
);
