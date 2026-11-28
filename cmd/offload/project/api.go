package project

// Start starts the project defined by projectFile, exactly as "offload project
// start" does. An empty projectFile means the default project file in the
// current directory. It exists so that other commands can reuse the project
// lifecycle without duplicating it.
func Start(projectFile string) error {
	startConfiguration.projectFile = projectFile
	return startMain(nil, nil)
}

// Terminate terminates the project defined by projectFile, exactly as
// "offload project terminate" does. An empty projectFile means the default
// project file in the current directory.
func Terminate(projectFile string) error {
	terminateConfiguration.projectFile = projectFile
	return terminateMain(nil, nil)
}
