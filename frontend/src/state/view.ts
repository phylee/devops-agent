const session = {
  viewEpoch: 0,
  dialogEpoch: 0,
  project: null as any,
  page: 'tasks',
  activeChat: '',
  newChat: false,
  showChats: false,
  taskOffset: 0,
  archivedChats: false,
};
const viewIdentity = () =>
  [
    session.viewEpoch,
    session.project?.Path || '',
    session.page,
    session.activeChat,
    session.newChat,
    session.showChats,
  ].join('|');

export { viewIdentity, session };
