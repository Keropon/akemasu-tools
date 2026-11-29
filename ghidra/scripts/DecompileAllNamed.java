// DecompileAllNamed.java — creates functions from .gnu.linkonce.t.* section
// names (GCC -ffunction-sections), names them from the section name, then
// decompiles every function to a file.
// Usage: analyzeHeadless ... -postScript DecompileAllNamed.java <outfile.c>
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.FunctionIterator;
import ghidra.program.model.listing.FunctionManager;
import ghidra.program.model.listing.Program;
import ghidra.program.model.address.Address;
import ghidra.program.model.address.AddressSet;
import ghidra.program.model.mem.MemoryBlock;
import ghidra.program.model.symbol.Namespace;
import ghidra.program.model.symbol.SourceType;
import ghidra.program.model.symbol.SymbolTable;

import java.io.PrintWriter;

public class DecompileAllNamed extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        String outPath = (args.length > 0) ? args[0] : "decompiled_named.c";
        PrintWriter w = new PrintWriter(outPath, "UTF-8");
        w.println("// Decompiled: " + currentProgram.getName());
        w.println("// Language: " + currentProgram.getLanguage().getLanguageID());
        w.println();

        FunctionManager fm = currentProgram.getFunctionManager();
        SymbolTable sym = currentProgram.getSymbolTable();

        // 1. Create functions from .gnu.linkonce.t.* sections
        int created = 0;
        for (MemoryBlock blk : currentProgram.getMemory().getBlocks()) {
            String n = blk.getName();
            if (!n.startsWith(".gnu.linkonce.t.")) continue;
            String fname = n.substring(".gnu.linkonce.t.".length());
            if (fname.isEmpty()) continue;
            Address a = blk.getStart();
            if (fm.getFunctionAt(a) == null) {
                try {
                    fm.createFunction(fname, a, new AddressSet(a, a.add(blk.getSize() - 1)),
                            ghidra.program.model.symbol.SourceType.IMPORTED);
                    created++;
                } catch (Exception e) {
                    // fall back: create an anonymous function, then name it
                    try {
                        AddressSet body = new AddressSet(a, a.add(blk.getSize() - 1));
                        Function f = fm.createFunction(null, null, a, body,
                                ghidra.program.model.symbol.SourceType.IMPORTED);
                        if (f != null) {
                            f.setName(fname, ghidra.program.model.symbol.SourceType.IMPORTED);
                            created++;
                        }
                    } catch (Exception e2) { /* skip */ }
                }
            }
        }
        println("Created " + created + " functions from section names");

        // 2. Decompile everything
        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);
        FunctionIterator funcs = fm.getFunctions(true);
        int n = 0;
        while (funcs.hasNext()) {
            Function f = funcs.next();
            DecompileResults res = decomp.decompileFunction(f, 60, monitor);
            if (res != null && res.decompileCompleted()) {
                w.println("/* ===== " + f.getName() + " @ " + f.getEntryPoint() + " =====");
                w.println("   size=0x" + Long.toHexString(f.getBody().getNumAddresses()) + " */");
                w.println(res.getDecompiledFunction().getC());
                w.println();
                n++;
            }
            if (monitor.isCancelled()) break;
        }
        w.close();
        decomp.dispose();
        println("Decompiled " + n + " functions -> " + outPath);
    }
}
