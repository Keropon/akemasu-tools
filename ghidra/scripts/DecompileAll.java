// DecompileAll.java — exports C decompilation of every function to a file.
// Usage: analyzeHeadless ... -postScript DecompileAll.java <outfile.c>
import ghidra.app.script.GhidraScript;
import ghidra.app.decompiler.DecompInterface;
import ghidra.app.decompiler.DecompileResults;
import ghidra.program.model.listing.Function;
import ghidra.program.model.listing.FunctionIterator;
import ghidra.program.model.address.Address;
import ghidra.program.model.symbol.SymbolTable;
import ghidra.program.model.symbol.Symbol;
import ghidra.program.model.symbol.SymbolType;

import java.io.PrintWriter;

public class DecompileAll extends GhidraScript {
    @Override
    public void run() throws Exception {
        String[] args = getScriptArgs();
        String outPath = (args.length > 0) ? args[0] : "decompiled.c";
        PrintWriter w = new PrintWriter(outPath, "UTF-8");

        DecompInterface decomp = new DecompInterface();
        decomp.openProgram(currentProgram);

        w.println("// Decompiled: " + currentProgram.getName());
        w.println("// Language: " + currentProgram.getLanguage().getLanguageID());
        w.println("// Compiler: " + currentProgram.getCompilerSpec().getCompilerSpecID());
        w.println();

        FunctionIterator funcs = currentProgram.getFunctionManager().getFunctions(true);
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
