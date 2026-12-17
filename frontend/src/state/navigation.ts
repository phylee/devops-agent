// Install cross-page actions at startup so pages never import the application entry.
type Navigation = {
  render: () => Promise<void>;
  inspectBuild: (ref: string) => Promise<void>;
  showBuildLogs: (ref: string) => Promise<void>;
};
let navigation: Navigation;
export function installNavigation(routes: Navigation) {
  navigation = routes;
}
export function render() {
  return navigation.render();
}
export function inspectBuild(ref: string) {
  return navigation.inspectBuild(ref);
}
export function showBuildLogs(ref: string) {
  return navigation.showBuildLogs(ref);
}
