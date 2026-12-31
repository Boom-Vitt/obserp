package main

import "testing"

func TestMemoryFixtureDataFactoryStoreIsOptIn(t *testing.T) {
	t.Parallel()
	env := testEnv()
	env.FixtureDataFactoryHome = ""
	rt, _ := startBoundTestDaemon(t, daemonConfig{Env: env})
	if rt.tempDataFactoryDir == "" || rt.dataFactory.Root != rt.tempDataFactoryDir {
		t.Fatalf("default fixture store = %q, want a temporary directory", rt.dataFactory.Root)
	}
	if rt.aiLifetime != nil {
		t.Fatal("a default fixture may start the managed MLX server")
	}

	dir := t.TempDir()
	env.FixtureDataFactoryHome = dir
	rt, _ = startBoundTestDaemon(t, daemonConfig{Env: env})
	if rt.dataFactory.Root != dir || rt.tempDataFactoryDir != "" {
		t.Fatalf("explicit fixture store = %q (temp %q), want %q", rt.dataFactory.Root, rt.tempDataFactoryDir, dir)
	}
	if rt.aiLifetime == nil {
		t.Fatal("a fixture that names its store cannot start the managed MLX server")
	}
}
