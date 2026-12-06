export default {
  name: "Video native material page acceptance",
  root: ".",
  executors: {
 originalAdoption:{type:"playwright",command:"node",args:["web/node_modules/@playwright/test/cli.js","test","--config","tests/original-migration-adoption.playwright.config.mjs"],dependencies:"real",timeoutMs:240000},
 remainingMigration:{type:"playwright",command:"node",args:["web/node_modules/@playwright/test/cli.js","test","--config","tests/remaining-migration.playwright.config.mjs"],dependencies:"real",timeoutMs:1200000},
 localSourceDesktop:{type:"playwright",command:"node",args:["web/node_modules/@playwright/test/cli.js","test","--config","tests/local-source-desktop.playwright.config.mjs"],dependencies:"real",timeoutMs:180000},
 localSource:{type:"playwright",command:"node",args:["web/node_modules/@playwright/test/cli.js","test","--config","tests/local-source.playwright.config.mjs"],dependencies:"real",timeoutMs:600000},
    nativeAssetsPage: {
      type: "pytest", command: ".runtime/venv/bin/python",
      args: ["-m", "pytest", "scripts/test-native-project-assets-browser.py", "-q"],
      dependencies: "real", timeoutMs: 900000,
    },
  },
};
