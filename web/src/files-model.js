"use strict";
const FileTreeModel = (() => {
  function tree(files) {
    const root = { name: "/", path: "", children: [], directory: true };
    for (const file of files) {
      const parts = file.path.split("/").filter(Boolean);
      let parent = root;
      parts.forEach((name, index) => {
        const path = parts.slice(0, index + 1).join("/"),
          directory = index < parts.length - 1;
        let node = parent.children.find(
          (n) => n.path === path && n.directory === directory,
        );
        if (!node) {
          node = { name, path, directory, children: [] };
          parent.children.push(node);
        }
        if (!directory) node.file = file;
        parent = node;
      });
    }
    function sort(node) {
      node.children.sort(
        (a, b) =>
          Number(b.directory) - Number(a.directory) ||
          a.name.localeCompare(b.name),
      );
      node.children.forEach(sort);
    }
    sort(root);
    return root;
  }
  function matching(files, query) {
    const q = query.trim().toLocaleLowerCase();
    return files.filter((file) => file.path.toLocaleLowerCase().includes(q));
  }
  return { tree, matching };
})();

export default FileTreeModel;
