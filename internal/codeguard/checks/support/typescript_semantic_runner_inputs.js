// Input recording for the Go-side result cache. Every file the compiler (or
// this runner) reads is reported with a SHA-256 of its raw bytes, and every
// negative or directory-shaped probe is reported with its outcome, so the
// caller can prove a cached result still matches the file system before it
// skips this runner. Anything the recorder cannot describe (a directory walk
// whose listing decides the result) marks the run uncacheable instead.
const crypto = require("crypto");

const recordedInputs = new Map();
let runnerCacheable = true;

function markUncacheable() {
  runnerCacheable = false;
}

function installInputRecorder() {
  recordFileContent(input.typescript_lib_path);
  const sys = ts.sys;
  wrapSys(sys, "readFile", (readFile) => function recordedReadFile(fileName, encoding) {
    recordFileContent(fileName);
    return readFile.call(sys, fileName, encoding);
  });
  wrapSys(sys, "fileExists", (fileExists) => function recordedFileExists(fileName) {
    const exists = fileExists.call(sys, fileName);
    recordProbe(fileName, exists ? "file-present" : "file-absent");
    return exists;
  });
  wrapSys(sys, "directoryExists", (directoryExists) => function recordedDirectoryExists(directoryName) {
    const exists = directoryExists.call(sys, directoryName);
    if (!exists) {
      recordProbe(directoryName, "dir-absent");
    }
    return exists;
  });
  wrapSys(sys, "getDirectories", (getDirectories) => function recordedGetDirectories(directoryName) {
    const directories = getDirectories.call(sys, directoryName);
    recordDirectoryListing(directoryName, directories);
    return directories;
  });
}

function wrapSys(sys, name, wrap) {
  if (typeof sys[name] === "function") {
    sys[name] = wrap(sys[name]);
  }
}

function recordInputKey(kind, fileName) {
  return `${kind}\u0000${path.resolve(String(fileName))}`;
}

function recordFileContent(fileName) {
  const absolute = path.resolve(String(fileName));
  const key = recordInputKey("file", absolute);
  if (recordedInputs.has(key)) {
    return;
  }
  let hash = "";
  try {
    const stat = fs.statSync(absolute);
    if (stat.isFile()) {
      hash = crypto.createHash("sha256").update(fs.readFileSync(absolute)).digest("hex");
    }
  } catch (error) {
    hash = "";
  }
  if (hash === "") {
    recordProbe(absolute, "file-absent");
    return;
  }
  recordedInputs.set(key, { path: absolute, kind: "file", hash });
}

function recordProbe(fileName, kind) {
  const absolute = path.resolve(String(fileName));
  const key = recordInputKey(kind, absolute);
  if (!recordedInputs.has(key)) {
    recordedInputs.set(key, { path: absolute, kind });
  }
}

function recordDirectoryListing(directoryName, directories) {
  const absolute = path.resolve(String(directoryName));
  const names = Array.from(directories || [], (name) => path.basename(String(name))).sort();
  const hash = crypto.createHash("sha256").update(names.join("\n")).digest("hex");
  recordedInputs.set(recordInputKey("dirs", absolute), { path: absolute, kind: "dirs", hash });
}

function recordedRunnerInputs() {
  return Array.from(recordedInputs.values()).sort((left, right) => {
    if (left.path !== right.path) {
      return left.path < right.path ? -1 : 1;
    }
    return left.kind < right.kind ? -1 : left.kind > right.kind ? 1 : 0;
  });
}
