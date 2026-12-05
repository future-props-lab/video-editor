export default {
  name: "Video native material page acceptance",
  root: ".",
  executors: {
    nativeAssetsPage: {
      type: "pytest", command: ".runtime/venv/bin/python",
      args: ["-m", "pytest", "scripts/test-native-project-assets-browser.py", "-q"],
      dependencies: "real", timeoutMs: 900000,
    },
  },
};
